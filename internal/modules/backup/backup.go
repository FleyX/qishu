// Package backup 只读取面板所有的明确条目，不遍历主机目录。
package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"qishu/internal/config"
	"qishu/internal/database"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"filippo.io/age"
	"golang.org/x/sys/unix"
)

const keyName = "backup.pub"

var namePattern = regexp.MustCompile(`^panel-[0-9]{13}-(core|history)-[a-f0-9]{64}\.age$`)
var invalid = errors.New("无法核验备份状态")

type Result struct {
	Download   *os.File `json:"-"`
	Size       int64    `json:"-"`
	Recipient  string   `json:"recipient"`
	Files      []string `json:"files"`
	Ciphertext []byte   `json:"ciphertext,omitempty"`
	Checked    *bool    `json:"checked,omitempty"`
}

func read(path string, limit int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Mode() != 0600 && st.Mode() != 0400 || st.Size() <= 0 || st.Size() > limit {
		return nil, invalid
	}
	stat := st.Sys().(*syscall.Stat_t)
	if int(stat.Uid) != os.Getuid() || stat.Nlink != 1 {
		return nil, invalid
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) != st.Size() {
		return nil, invalid
	}
	return b, nil
}

func List(dir string) (Result, error) {
	var out Result
	if err := config.CheckStateDir(dir); err != nil {
		return out, err
	}
	b, err := read(filepath.Join(dir, keyName), 128)
	if err == nil {
		out.Recipient = string(b)
		if _, err = age.ParseX25519Recipient(out.Recipient); err != nil {
			return out, invalid
		}
	} else if !os.IsNotExist(err) {
		return out, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out, err
	}
	for _, v := range entries {
		if namePattern.MatchString(v.Name()) {
			out.Files = append(out.Files, v.Name())
		}
	}
	slices.Reverse(out.Files)
	return out, nil
}

func Challenge(recipient string) ([]byte, string, error) {
	key, err := age.ParseX25519Recipient(recipient)
	if err != nil || key.String() != recipient {
		return nil, "", invalid
	}
	proof := rand.Text()
	var buf bytes.Buffer
	w, err := age.Encrypt(&buf, key)
	if err != nil {
		return nil, "", err
	}
	if _, err = io.WriteString(w, proof); err != nil || w.Close() != nil {
		return nil, "", invalid
	}
	return buf.Bytes(), proof, nil
}

type destination struct {
	dir       string
	committed func(*os.File, string) error
}

func publish(dir string, write func(io.Writer) (string, error), authorize func() error) error {
	return destination{dir: dir}.publish(write, authorize)
}

// 回读临时文件后同目录原子发布，已有目标永不替换。
func (target destination) publish(write func(io.Writer) (string, error), authorize func() error) error {
	dir := target.dir
	if err := config.CheckStateDir(dir); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	original, err := d.Stat()
	if err != nil {
		return err
	}
	// 匿名文件没有可被替换的临时路径，失败时关闭即可回收。
	fd, err := unix.Openat(int(d.Fd()), ".", unix.O_TMPFILE|unix.O_RDWR|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "backup")
	defer f.Close()
	expected := sha256.New()
	name, err := write(io.MultiWriter(f, expected))
	if err == nil {
		err = f.Sync()
	}
	if err == nil {
		actual := sha256.New()
		if _, err = f.Seek(0, io.SeekStart); err == nil {
			_, err = io.Copy(actual, f)
		}
		if !bytes.Equal(actual.Sum(nil), expected.Sum(nil)) {
			err = invalid
		}
	}
	if err != nil {
		return err
	}
	if err = authorize(); err != nil {
		return err
	}
	current, e := os.Lstat(dir)
	st, se := f.Stat()
	if e != nil || !os.SameFile(original, current) || config.CheckStateDir(dir) != nil || se != nil || st.Mode() != 0600 || st.Sys().(*syscall.Stat_t).Nlink != 0 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		return invalid
	}
	if err = unix.Linkat(unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", f.Fd()), int(d.Fd()), name, unix.AT_SYMLINK_FOLLOW); err != nil {
		return err
	}
	if err = d.Sync(); err != nil {
		return err
	}
	if target.committed != nil {
		return target.committed(f, name)
	}
	return nil
}

func Activate(dir, recipient string, authorize func() error) error {
	if _, err := age.ParseX25519Recipient(recipient); err != nil {
		return invalid
	}
	return publish(dir, func(w io.Writer) (string, error) { _, err := io.WriteString(w, recipient); return keyName, err }, authorize)
}

type manifest struct {
	Version          int
	CreatedAt        int64
	Host             string
	Recipient        string
	History          bool
	HTTPS            bool
	Effective        config.Config
	TaskDays         int
	NotificationDays int
}

func host() (string, error) {
	b, err := os.ReadFile("/etc/machine-id")
	if err != nil || !regexp.MustCompile("^[0-9a-f]{32}$").MatchString(strings.TrimSpace(string(b))) || strings.TrimSpace(string(b)) == strings.Repeat("0", 32) {
		return "", invalid
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte("qishu-backup-v1:"+strings.TrimSpace(string(b))))), nil
}

func Create(ctx context.Context, c config.Config, db *sql.DB, recipient string, metrics *os.File, authorize func() error) error {
	lock, err := Lock(c.DataDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	return create(ctx, c, db, recipient, metrics, authorize, destination{dir: c.DataDir})
}

func create(ctx context.Context, c config.Config, db *sql.DB, recipient string, metrics *os.File, authorize func() error, target destination) error {
	key, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		return invalid
	}
	machine, err := host()
	if err != nil {
		return err
	}
	raw, versions, err := c.BackupSettings()
	if err != nil {
		return err
	}
	pem, err := read(filepath.Join(c.DataDir, "https.pem"), 65536)
	if err != nil && (c.Mode == "native" || !os.IsNotExist(err)) {
		return invalid
	}
	snapshot, err := database.Snapshot(ctx, db, c.DataDir, "")
	if err != nil {
		return err
	}
	defer snapshot.Close()
	now := time.Now().UnixMilli()
	info, err := json.Marshal(manifest{1, now, machine, recipient, metrics != nil, pem != nil, c, c.TaskDays, c.NotificationDays})
	if err != nil {
		return err
	}
	return target.publish(func(dst io.Writer) (string, error) {
		hash := sha256.New()
		enc, err := age.Encrypt(io.MultiWriter(dst, hash), key)
		if err != nil {
			return "", err
		}
		archive := tar.NewWriter(enc)
		for _, part := range []struct {
			name string
			data []byte
		}{
			{"manifest.json", info}, {"config.json", raw}, {"settings-history.json", versions}, {"https.pem", pem},
		} {
			if part.data == nil {
				continue
			}
			if ctx.Err() != nil || archive.WriteHeader(&tar.Header{Name: part.name, Mode: 0600, Size: int64(len(part.data))}) != nil {
				return "", invalid
			}
			if _, err := archive.Write(part.data); err != nil {
				return "", err
			}
		}
		for _, part := range []struct {
			name string
			file *os.File
		}{{"qishu.db", snapshot}, {"metrics.db", metrics}} {
			if part.file == nil {
				continue
			}
			st, e := part.file.Stat()
			if e != nil || archive.WriteHeader(&tar.Header{Name: part.name, Mode: 0600, Size: st.Size()}) != nil {
				return "", invalid
			}
			if n, e := io.Copy(archive, contextReader{ctx, part.file}); e != nil || n != st.Size() {
				return "", invalid
			}
		}
		if archive.Close() != nil || enc.Close() != nil {
			return "", invalid
		}
		scope := "core"
		if metrics != nil {
			scope = "history"
		}
		return fmt.Sprintf("panel-%d-%s-%x.age", now, scope, hash.Sum(nil)), nil
	}, func() error {
		if _, err := os.Lstat(filepath.Join(c.DataDir, "restore.pending")); !os.IsNotExist(err) {
			return config.Recovery
		}
		// 大库复制可能跨过证书有效期，发布时检查实际打包的字节。
		if pem != nil {
			if _, err := config.ParseCertificate(pem); err != nil {
				return invalid
			}
		}
		current, history, err := c.BackupSettings()
		pub, e := read(filepath.Join(c.DataDir, keyName), 128)
		cert, ce := read(filepath.Join(c.DataDir, "https.pem"), 65536)
		if err != nil || e != nil || string(pub) != recipient || !bytes.Equal(current, raw) || !bytes.Equal(history, versions) || !bytes.Equal(cert, pem) || ce != nil && !os.IsNotExist(ce) {
			return invalid
		}
		return authorize()
	})
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func (out *Result) Check(ctx context.Context, dir, name string, download bool) error {
	if !namePattern.MatchString(name) || !slices.Contains(out.Files, name) || config.CheckStateDir(dir) != nil {
		return invalid
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() {
		if out.Download != f {
			f.Close()
		}
	}()
	st, err := f.Stat()
	if err != nil || st.Mode() != 0600 && st.Mode() != 0400 || st.Sys().(*syscall.Stat_t).Nlink != 1 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		return invalid
	}
	const magic = "age-encryption.org/v1\n"
	header := make([]byte, len(magic))
	hash := sha256.New()
	r := io.TeeReader(contextReader{ctx, f}, hash)
	_, err = io.ReadFull(r, header)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return err
	}
	n, err := io.Copy(io.Discard, r)
	if err != nil {
		return err
	}
	ok := string(header) == magic && n+int64(len(header)) == st.Size() && strings.HasSuffix(name, fmt.Sprintf("-%x.age", hash.Sum(nil)))
	out.Checked = &ok
	if download && ok {
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		out.Download = f
		out.Size = st.Size()
	}
	return nil
}
