package disks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// PoolDevices 已校验当前命名空间的系统盘、挂载和交换设备。删除还需证明 PID 1 看到相同挂载。
func DeleteDeviceEvidence(ctx context.Context, members map[string]bool) string {
	devices, err := PoolDevices(ctx, members)
	if err != nil || devices == "" {
		return ""
	}
	return deleteBootEvidence(os.DirFS("/"), devices)
}
func deleteBootEvidence(f fs.FS, devices string) string {
	mounts := read(f, "proc/1/mountinfo")
	if mounts == "" || mounts != read(f, "proc/self/mountinfo") {
		return ""
	}
	cmd := read(f, "proc/cmdline")
	if cmd == "" || strings.Contains(strings.ToLower(cmd), "zfs") || strings.Contains(cmd, "/dev/zvol/") || strings.Contains(cmd, "/dev/zd") {
		return ""
	}
	crypt, err := fs.ReadFile(f, "etc/crypttab")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	for line := range strings.SplitSeq(string(crypt), "\n") {
		if strings.TrimSpace(strings.SplitN(line, "#", 2)[0]) != "" {
			return ""
		}
	}
	tab, err := fs.ReadFile(f, "etc/fstab")
	if err != nil {
		return ""
	}
	// 额外拒绝直接引用 zd 设备或包含未解析转义的启动来源。
	for line := range strings.SplitSeq(string(tab), "\n") {
		a := strings.Fields(strings.SplitN(line, "#", 2)[0])
		if len(a) > 0 && (strings.HasPrefix(a[0], "/dev/zd") || strings.Contains(a[0], "\\")) {
			return ""
		}
	}
	return fingerprint(fmt.Sprintf("%q %q %q %q %q", devices, mounts, cmd, crypt, tab))
}
