package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"qishu/internal/config"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Lock 与数据库初始化共用目录锁，避免在迁移期间读取或发布。
func Lock(dir string) (*os.File, error) {
	if config.CheckStateDir(dir) != nil {
		return nil, invalid
	}
	d, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if unix.Flock(int(d.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		d.Close()
		return nil, config.Conflict
	}
	return d, nil
}

const marker = "user.qishu.schedule.v1"

// 绑定策略和具体文件，复制过来的扩展属性不能让手动副本进入轮换。
func ownership(policy, name string, info os.FileInfo) []byte {
	st := info.Sys().(*syscall.Stat_t)
	h := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d:%d", policy, name, st.Dev, st.Ino)))
	return h[:]
}

type candidate struct {
	name string
	info os.FileInfo
}

func (file candidate) unchanged(dir string) bool {
	current, err := os.Lstat(filepath.Join(dir, file.name))
	return err == nil && os.SameFile(file.info, current) && file.info.Sys().(*syscall.Stat_t).Ctim == current.Sys().(*syscall.Stat_t).Ctim
}

// Schedule 由调用方持有状态目录锁。目标目录再单独互斥。
func Schedule(ctx context.Context, c config.Config, db *sql.DB, dir string, keep int) error {
	return schedule(ctx, c, dir, keep, func(recipient string, verify func() error, target destination) error {
		return create(ctx, c, db, recipient, nil, verify, target)
	})
}

func schedule(ctx context.Context, c config.Config, dir string, keep int, generate func(string, func() error, destination) error) error {
	if keep < 1 || keep > 1000 || dir == c.DataDir || strings.HasPrefix(dir, c.DataDir+"/") || strings.HasPrefix(c.DataDir, dir+"/") {
		return invalid
	}
	d, err := Lock(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	original, err := d.Stat()
	if err != nil {
		return err
	}
	verify := func() error {
		current, e := os.Lstat(dir)
		if e != nil || !os.SameFile(original, current) || config.CheckStateDir(dir) != nil {
			return invalid
		}
		return ctx.Err()
	}
	state, err := List(c.DataDir)
	if err != nil || state.Recipient == "" {
		return invalid
	}
	machine, err := host()
	if err != nil {
		return err
	}
	policy := strings.Join([]string{machine, c.DataDir, dir, state.Recipient}, "\x00")
	files, err := List(dir)
	if err != nil {
		return err
	}
	var managed []candidate
	for _, name := range files.Files {
		if !strings.Contains(name, "-core-") {
			continue
		}
		path := filepath.Join(dir, name)
		info, e := os.Lstat(path)
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			continue
		}
		var tag [sha256.Size]byte
		n, e := unix.Lgetxattr(path, marker, tag[:])
		if errors.Is(e, unix.ENODATA) {
			continue
		}
		if e != nil {
			return e
		}
		if !bytes.Equal(tag[:n], ownership(policy, name, info)) {
			continue
		}
		// 受管副本损坏或身份不明时保留全部旧文件，先由操作者核对。
		if files.Check(ctx, dir, name, false) != nil || !*files.Checked {
			return invalid
		}
		managed = append(managed, candidate{name, info})
	}
	// 目录同步成功后在同一描述符上设置标记，避免接管同名替换物。
	var fresh candidate
	target := destination{dir: dir, committed: func(f *os.File, name string) error {
		if verify() != nil || !namePattern.MatchString(name) || len(managed) > 0 && name[:19] <= managed[0].name[:19] {
			return invalid
		}
		info, e := f.Stat()
		current, ce := os.Lstat(filepath.Join(dir, name))
		if e != nil || ce != nil || !os.SameFile(info, current) || info.Sys().(*syscall.Stat_t).Nlink != 1 {
			return invalid
		}
		if e = unix.Fsetxattr(int(f.Fd()), marker, ownership(policy, name, info), unix.XATTR_CREATE); e != nil {
			return e
		}
		if e = f.Sync(); e != nil {
			return errors.Join(e, unix.Fremovexattr(int(f.Fd()), marker))
		}
		info, e = f.Stat()
		if e != nil {
			return e
		}
		fresh = candidate{name, info}
		return nil
	}}
	if err = generate(state.Recipient, verify, target); err != nil {
		return err
	}
	if fresh.info == nil || !fresh.unchanged(dir) {
		return invalid
	}
	if len(managed) < keep {
		return nil
	}
	for _, file := range managed {
		if !file.unchanged(dir) {
			return invalid
		}
	}
	for _, old := range managed[keep-1:] {
		if verify() != nil || !fresh.unchanged(dir) || !old.unchanged(dir) {
			return invalid
		}
		if err = unix.Unlinkat(int(d.Fd()), old.name, 0); err != nil {
			return err
		}
	}
	return d.Sync()
}
