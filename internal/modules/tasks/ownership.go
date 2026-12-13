package tasks

import (
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func managed(name string, u, p properties, verified func(string) bool) bool {
	const dir = "/etc/systemd/system/"
	service := strings.TrimSuffix(name, ".timer") + ".service"
	if strings.Contains(name, "/") || value[string](u, "Id") != name || value[string](u, "FragmentPath") != dir+name || value[string](p, "Unit") != service {
		return false
	}
	return verified(dir+name) && verified(dir+service)
}

// 只接受根账户独占写入的普通文件。仅读取固定标记，不解析服务命令。
func marked(path string) bool {
	const marker = "# Managed by Qishu\n"
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != 0 || st.Mode&0022 != 0 || st.Nlink != 1 {
		return false
	}
	// 先确认文件类型再打开同一 inode，避免触碰设备、管道或被替换的路径。
	reader, err := unix.Open("/proc/self/fd/"+strconv.Itoa(fd), unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer unix.Close(reader)
	buf := make([]byte, len(marker))
	n, err := unix.Read(reader, buf)
	return err == nil && n == len(marker) && string(buf) == marker
}
