package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/backup"
	"qishu/internal/modules/monitor"
	"reflect"
	"strings"
	"syscall"
)

var errRestorePending = errors.New("恢复结果待核对，请保持停服并检查 restore.pending/old 和当前状态，参见 docs/deployment.md")

// 管理员重置允许在线执行，因此仅与恢复互斥。
func LockAdmin(dir string) (*os.File, error) { return lockState(dir, "restore.lock", syscall.LOCK_SH) }

func currentConfig(c config.Config) bool {
	live, err := config.Load()
	return err == nil && reflect.DeepEqual(live, c)
}

func Restore(ctx context.Context, c config.Config, path string, secret io.Reader) (string, error) {
	if c.DataDir == "" || config.CheckStateDir(c.DataDir) != nil {
		return "", config.Recovery
	}
	web, err := lockWeb(c.DataDir)
	if err != nil {
		return "", err
	}
	defer web.Close()
	admin, err := lockState(c.DataDir, "restore.lock", syscall.LOCK_EX)
	if err != nil {
		return "", err
	}
	defer admin.Close()
	if !currentConfig(c) {
		return "", config.Conflict
	}
	work, err := os.MkdirTemp(c.DataDir, "restore-")
	if err != nil {
		return "", err
	}
	defer func() {
		if work != "" {
			os.RemoveAll(work)
		}
	}()
	stage, old := filepath.Join(work, "new"), filepath.Join(work, "old")
	if os.Mkdir(stage, 0700) != nil || os.Mkdir(old, 0700) != nil {
		return "", config.ReadOnly
	}
	archive, err := backup.Unpack(ctx, path, stage, secret)
	if err != nil {
		return "", err
	}
	files := archive.Files
	if !verifyStage(stage, files) {
		return "", config.Recovery
	}
	settings, err := c.PrepareRestore(stage, old, archive.Effective)
	if err != nil {
		return "", err
	}
	if _, ok := files["https.pem"]; ok {
		if _, err = certificate(stage, nil); err != nil {
			return "", err
		}
	}
	if _, ok := files["metrics.db"]; ok {
		if err = monitor.CheckHistory(ctx, stage); err != nil {
			return "", err
		}
	}
	if !matchesCandidate(filepath.Join(stage, "qishu.db"), files["qishu.db"]) {
		return "", config.Recovery
	}
	if err = database.PrepareRestore(ctx, stage); err != nil {
		return "", err
	}
	// 隔离旧授权会修改主库，绑定同一文件的新内容，再做完整性复查。
	db, err := fingerprint(filepath.Join(stage, "qishu.db"))
	if err != nil || !os.SameFile(db.Info, files["qishu.db"].Info) {
		return "", config.Recovery
	}
	files["qishu.db"] = db
	if _, err = database.Check(ctx, stage); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(c.DataDir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "qishu.db-") || strings.HasPrefix(name, "metrics.db-") || strings.HasSuffix(name, ".pending") {
			return "", config.Recovery
		}
	}
	names := []string{"qishu.db", "metrics.db", "https.pem", "settings-history.json"}
	originals := map[string]os.FileInfo{}
	for _, name := range names {
		info, e := preserve(filepath.Join(c.DataDir, name), filepath.Join(old, name))
		if e != nil {
			return "", e
		}
		originals[name] = info
	}
	for _, dir := range []string{old, stage, work} {
		if err = syncDir(dir); err != nil {
			return "", err
		}
	}
	pending := filepath.Join(c.DataDir, "restore.pending")
	saved := work + "-complete"
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if moveNew(work, pending) != nil {
		return "", config.Recovery
	}
	work = ""
	return switchRestore(c.DataDir, pending, saved, names, originals, files, settings.Apply, settings.Verify)
}

func switchRestore(dir, pending, saved string, names []string, originals map[string]os.FileInfo, files map[string]backup.Candidate, apply func() error, verify func() bool) (string, error) {
	// 此后失败保留现场。跨目录切换不能作为一次原子提交，启动必须先检查标记。
	stage := filepath.Join(pending, "new")
	if files["qishu.db"].Info == nil || syncDir(dir) != nil || !verifyStage(stage, files) || apply() != nil || !verify() {
		return "", errRestorePending
	}
	for _, name := range names {
		dst, src := filepath.Join(dir, name), filepath.Join(pending, "new", name)
		file, hasNew := files[name]
		if !matchesCandidate(src, file) {
			return "", errRestorePending
		}
		if info := originals[name]; info != nil {
			current, e := os.Lstat(dst)
			if e != nil || !os.SameFile(info, current) || info.Size() != current.Size() || info.ModTime() != current.ModTime() {
				return "", errRestorePending
			}
			if hasNew {
				e = os.Rename(src, dst)
			} else {
				e = os.Remove(dst)
			}
			if e != nil {
				return "", errRestorePending
			}
		} else if !matchesCandidate(dst, backup.Candidate{}) || hasNew && moveNew(src, dst) != nil {
			return "", errRestorePending
		}
		if !matchesCandidate(dst, file) {
			return "", errRestorePending
		}
	}
	remaining := map[string]backup.Candidate{}
	if cfg, ok := files["config.json"]; ok {
		remaining["config.json"] = cfg
	}
	if syncDir(stage) != nil || syncDir(dir) != nil || !verifyStage(stage, remaining) {
		return "", errRestorePending
	}
	for _, name := range names {
		if !matchesCandidate(filepath.Join(dir, name), files[name]) {
			return "", errRestorePending
		}
	}
	if !verify() || moveNew(pending, saved) != nil {
		return "", errRestorePending
	}
	if syncDir(dir) != nil {
		return "", errors.New("请停服核对 restore-*-complete 和当前状态，目录同步结果未知")
	}
	return filepath.Join(saved, "old"), nil
}

func fingerprint(path string) (backup.Candidate, error) {
	var empty backup.Candidate
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return empty, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Mode() != 0600 {
		return empty, config.Recovery
	}
	stat := st.Sys().(*syscall.Stat_t)
	if stat.Nlink != 1 || int(stat.Uid) != os.Getuid() {
		return empty, config.Recovery
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	current, e := os.Lstat(path)
	if err != nil || n != st.Size() || e != nil || !os.SameFile(st, current) || current.Size() != st.Size() || current.ModTime() != st.ModTime() {
		return empty, config.Recovery
	}
	return backup.Candidate{Info: st, Digest: [32]byte(h.Sum(nil))}, nil
}

func matchesCandidate(path string, want backup.Candidate) bool {
	if want.Info == nil {
		_, err := os.Lstat(path)
		return errors.Is(err, syscall.ENOENT)
	}
	got, err := fingerprint(path)
	return err == nil && os.SameFile(got.Info, want.Info) && got.Info.ModTime() == want.Info.ModTime() && got.Digest == want.Digest
}

func verifyStage(dir string, files map[string]backup.Candidate) bool {
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(files) {
		return false
	}
	for _, entry := range entries {
		file, ok := files[entry.Name()]
		if !ok || !matchesCandidate(filepath.Join(dir, entry.Name()), file) {
			return false
		}
	}
	return true
}

func moveNew(from, to string) error {
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}
func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func preserve(path, target string) (os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Mode() != 0600 && st.Mode() != 0400 {
		return nil, config.ReadOnly
	}
	stat := st.Sys().(*syscall.Stat_t)
	if int(stat.Uid) != os.Getuid() || stat.Nlink != 1 {
		return nil, config.ReadOnly
	}
	if n, e := unix.Flistxattr(int(f.Fd()), nil); e != nil || n != 0 {
		return nil, config.ReadOnly
	}
	dst, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_EXCL, st.Mode())
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(dst, f)
	if err == nil {
		err = dst.Sync()
	}
	if dst.Close() != nil || err != nil || n != st.Size() {
		return nil, config.Recovery
	}
	return st, nil
}
