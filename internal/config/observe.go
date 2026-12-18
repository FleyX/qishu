package config

import "os"

// 开关放在面板账户不可写的系统目录。无法确认开关缺失时保守限制权限。
func ObservationOnly() bool {
	_, err := os.Lstat("/etc/qishu/observe")
	return !os.IsNotExist(err)
}
