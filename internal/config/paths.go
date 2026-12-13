package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func checkParents(path string, uid int) error {
	if !filepath.IsAbs(path) || path == "/" || filepath.Clean(path) != path {
		return errors.New("请为 QISHU_CONFIG 和 QISHU_DATA_DIR 使用规范绝对路径，去除 .、.. 和多余斜杠")
	}
	// 从根开始逐级建立信任。共享临时目录的 sticky 位只保护已存在且属主可信的子项。
	dir := "/"
	for _, part := range strings.Split(filepath.Dir(path), "/") {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return errors.New("请检查配置和数据的父目录存在、可访问且不经过符号链接")
		}
		owner := int(info.Sys().(*syscall.Stat_t).Uid)
		if (owner != 0 && owner != uid) || (info.Mode()&0022 != 0 && info.Mode()&os.ModeSticky == 0) {
			return errors.New("请使用 root 或 Web 账户持有的父目录，禁止其他账户替换配置或数据目录")
		}
	}
	return nil
}

func checkDataDir(path string, uid int) error {
	if err := checkParents(path, uid); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || int(info.Sys().(*syscall.Stat_t).Uid) != uid ||
		info.Mode().Perm() != 0700 || syscall.Access(path, 7) != nil {
		return errors.New("请为 QISHU_DATA_DIR 准备 Web 账户持有、可读写和进入的 0700 目录，禁止符号链接")
	}
	// 默认 ACL 会影响新建文件，不能从当前目录的权限位判断。
	_, err = syscall.Getxattr(path, "system.posix_acl_default", nil)
	if err != syscall.ENODATA && err != syscall.ENOTSUP {
		return errors.New("请为 QISHU_DATA_DIR 选择能确认无默认 ACL 的独立目录，保留原有 ACL")
	}
	return nil
}

// CheckStateDir 在打开独立历史库前复核运行账户和目录边界。
func CheckStateDir(path string) error { return checkDataDir(path, os.Getuid()) }
