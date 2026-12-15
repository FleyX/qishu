package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/backup"
	"qishu/internal/modules/monitor"
)

var errResetPending = errors.New("清除结果待核对，请保持停服，保留 reset.pending 和剩余文件，参见 docs/deployment.md")
var migrationCopy = regexp.MustCompile(`^qishu\.db\.v([1-9][0-9]*)\.[0-9]{1,10}\.(bak|rolled-back)$`)

type resetIdentity struct {
	dev, ino uint64
	changed  syscall.Timespec
}

// 状态目录仅允许专用账户写入。绑定 inode 和变更时间，确认期间的改写也须重新预览。
func resetFile(path string) (resetIdentity, error) {
	st, err := os.Lstat(path)
	if err != nil || st.Mode() != 0600 && st.Mode() != 0400 {
		return resetIdentity{}, config.ReadOnly
	}
	stat := st.Sys().(*syscall.Stat_t)
	if n, e := unix.Llistxattr(path, nil); e != nil || n != 0 || stat.Nlink != 1 || int(stat.Uid) != os.Getuid() {
		return resetIdentity{}, config.ReadOnly
	}
	return resetIdentity{stat.Dev, stat.Ino, stat.Ctim}, nil
}

func resetFiles(dir, cfg string, finishing bool) (map[string]resetIdentity, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := make(map[string]resetIdentity)
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(dir, name)
		switch {
		case finishing && name == "reset.pending":
			continue
		case name == "qishu.db", name == "metrics.db", name == "settings-history.json", name == "https.pem", name == "backup.pub", migrationCopy.MatchString(name):
			if path == cfg {
				return nil, config.Conflict
			}
		case strings.HasPrefix(name, "qishu.db-"), strings.HasPrefix(name, "metrics.db-"),
			strings.HasPrefix(name, "qishu.db."), strings.HasPrefix(name, "metrics.db."),
			strings.HasSuffix(name, ".pending"), strings.HasPrefix(name, "restore-"),
			strings.HasPrefix(name, ".snapshot-"), strings.HasPrefix(name, ".https-"), strings.HasPrefix(name, ".settings-"):
			return nil, fmt.Errorf("请停服核对并单独处理保留现场或未知文件 %q，未自动清除", name)
		default:
			continue
		}
		id, err := resetFile(path)
		if err != nil {
			return nil, err
		}
		files[path] = id
	}
	return files, nil
}

func Reset(ctx context.Context, c config.Config, confirm func(string, int) bool) error {
	dir := c.DataDir
	if config.CheckStateDir(dir) != nil {
		return config.Recovery
	}
	web, err := lockWeb(dir)
	if err != nil {
		return err
	}
	defer web.Close()
	admin, err := lockState(dir, "restore.lock", syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer admin.Close()
	if !currentConfig(c) {
		return config.Conflict
	}
	settings, err := c.PrepareReset()
	if err != nil {
		return err
	}
	cfg := settings.Path()
	var original resetIdentity
	if cfg != "" {
		if strings.HasSuffix(cfg, ".age") {
			return config.Conflict
		}
		original, err = resetFile(cfg)
		if err != nil {
			return err
		}
	}
	files, err := resetFiles(dir, cfg, false)
	if err != nil {
		return err
	}
	if _, err = database.Check(ctx, dir); err != nil {
		return err
	}
	for path := range files {
		name := filepath.Base(path)
		switch name {
		case "metrics.db":
			if err = monitor.CheckHistory(ctx, dir); err != nil {
				return err
			}
		case "backup.pub":
			if _, err = backup.List(dir); err != nil {
				return err
			}
		case "https.pem":
			if st, e := os.Lstat(path); e != nil || st.Size() > 65536 {
				return config.Recovery
			}
			if _, err = tls.LoadX509KeyPair(path, path); err != nil {
				return config.Recovery
			}
		default:
			if m := migrationCopy.FindStringSubmatch(name); m != nil && !database.CheckMigrationCopy(ctx, path, m[1]) {
				return config.Recovery
			}
		}
	}
	if !confirm(cfg, len(files)) {
		return errors.New("未确认，已取消清除")
	}
	current, err := resetFiles(dir, cfg, false)
	if err != nil || !maps.Equal(current, files) || !currentConfig(c) {
		return config.Conflict
	}
	if cfg != "" {
		if got, e := resetFile(cfg); e != nil || got != original {
			return config.Conflict
		}
	}
	// 交互期间锁文件若被替换，当前描述符已不能排除另一实例。
	for _, lock := range []*os.File{web, admin} {
		held, e := lock.Stat()
		live, le := os.Lstat(lock.Name())
		if e != nil || le != nil || !os.SameFile(held, live) {
			return errWebLock
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return finishReset(dir, files, settings)
}

func finishReset(dir string, files map[string]resetIdentity, settings config.RestoreSettings) error {
	pending := filepath.Join(dir, "reset.pending")
	if err := os.Mkdir(pending, 0700); err != nil {
		return err
	}
	// 配置可能跨文件系统。先持久化阻断标记，任何部分失败都不得自动重建空库。
	if syncDir(dir) != nil || settings.Apply() != nil || !settings.Verify() {
		return errResetPending
	}
	// 固定删除顺序，便于中断后逐项核对剩余文件。
	for _, path := range slices.Sorted(maps.Keys(files)) {
		id := files[path]
		if current, e := resetFile(path); e != nil || current != id || unix.Unlink(path) != nil {
			return errResetPending
		}
	}
	if syncDir(dir) != nil || !settings.Verify() {
		return errResetPending
	}
	remaining, err := resetFiles(dir, settings.Path(), true)
	if err != nil || len(remaining) != 0 {
		return errResetPending
	}
	if unix.Rmdir(pending) != nil {
		return errResetPending
	}
	if syncDir(dir) != nil {
		return errors.New("清除后目录同步结果未知，请保持停服并核对状态")
	}
	return nil
}
