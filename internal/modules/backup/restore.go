package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"qishu/internal/config"
	"strings"
	"syscall"

	"filippo.io/age"
)

type Candidate struct {
	Info   os.FileInfo
	Digest [sha256.Size]byte
}

type Restored struct {
	Effective config.Config
	Files     map[string]Candidate
}

// Unpack 仅向独占的空暂存目录写入固定名称。返回成功前不使用任何解密内容。
func Unpack(ctx context.Context, path, dir string, secret io.Reader) (Restored, error) {
	machine, err := host()
	if err != nil {
		return Restored{}, err
	}
	return unpack(ctx, path, dir, secret, machine)
}

func unpack(ctx context.Context, path, dir string, secret io.Reader, machine string) (Restored, error) {
	var empty Restored
	files := map[string]Candidate{}
	key, err := io.ReadAll(io.LimitReader(secret, 256))
	if err != nil || len(key) >= 256 || !namePattern.MatchString(filepath.Base(path)) {
		return empty, invalid
	}
	id, err := age.ParseX25519Identity(strings.TrimSpace(string(key)))
	if err != nil {
		return empty, invalid
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return empty, invalid
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return empty, invalid
	}
	hash := sha256.New()
	plain, err := age.Decrypt(io.TeeReader(contextReader{ctx, f}, hash), id)
	if err != nil {
		return empty, invalid
	}
	// tar 允许缺尾块。单独计数并读到 age 的认证 EOF，拒绝截断及尾随内容。
	stream := &io.LimitedReader{R: plain, N: st.Size()}
	tr := tar.NewReader(stream)
	var padding int64
	seen := map[string]bool{}
	var m manifest
	for {
		before := stream.N
		h, e := tr.Next()
		if e == io.EOF {
			if before-stream.N != padding+1024 {
				return empty, invalid
			}
			break
		}
		if e != nil || h.Typeflag != tar.TypeReg || h.Mode != 0600 || h.Size <= 0 || h.Size > st.Size() || seen[h.Name] {
			return empty, invalid
		}
		padding = (512 - h.Size%512) % 512
		switch h.Name {
		case "manifest.json", "config.json", "settings-history.json", "https.pem":
			if h.Size > 65536 {
				return empty, invalid
			}
		case "qishu.db", "metrics.db":
		default:
			return empty, invalid
		}
		seen[h.Name] = true
		if h.Name == "manifest.json" {
			b, e := io.ReadAll(tr)
			if e != nil || json.Unmarshal(b, &m, json.RejectUnknownMembers(true)) != nil {
				return empty, invalid
			}
			// 版本一总是写全字段，不能把缺项或 null 当作默认值。
			expected, e := json.Marshal(m)
			input, canonical := jsontext.Value(b), jsontext.Value(expected)
			if e != nil || input.Canonicalize() != nil || canonical.Canonicalize() != nil || !bytes.Equal(input, canonical) {
				return empty, invalid
			}
			continue
		}
		dst, e := os.OpenFile(filepath.Join(dir, h.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return empty, e
		}
		digest := sha256.New()
		n, e := io.Copy(io.MultiWriter(dst, digest), tr)
		if e == nil {
			e = dst.Sync()
		}
		info, statErr := dst.Stat()
		if dst.Close() != nil || e != nil || statErr != nil || n != h.Size {
			return empty, invalid
		}
		files[h.Name] = Candidate{info, [32]byte(digest.Sum(nil))}
	}
	if n, e := io.Copy(io.Discard, plain); e != nil || n != 0 {
		return empty, invalid
	}
	scope := "core"
	if m.History {
		scope = "history"
	}
	if !seen["manifest.json"] || m.CreatedAt <= 0 || m.TaskDays < 0 || m.TaskDays > 3650 || m.NotificationDays < 0 || m.NotificationDays > 3650 || m.Version != 1 || m.Host != machine || m.Recipient != id.Recipient().String() ||
		!seen["qishu.db"] || m.HTTPS != seen["https.pem"] || m.Effective.Mode == "native" && !m.HTTPS ||
		m.History != seen["metrics.db"] || filepath.Base(path) != fmt.Sprintf("panel-%d-%s-%x.age", m.CreatedAt, scope, hash.Sum(nil)) {
		return empty, invalid
	}
	m.Effective.TaskDays, m.Effective.NotificationDays = m.TaskDays, m.NotificationDays
	return Restored{m.Effective, files}, nil
}
