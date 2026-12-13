package environment

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

var probes = []struct{ name, bin, path string }{
	{"zfs", "usr/sbin/zpool", "proc/spl/kstat/zfs"},
	{"smb", "usr/sbin/smbd", "etc/samba/smb.conf"},
	{"nfs", "usr/sbin/exportfs", "etc/exports"},
	{"timers", "usr/bin/systemctl", "etc/systemd/system"},
}

// 只打开固定路径，拒绝链接和跨挂载点。先检查类型，避免打开设备或管道。
func open(root, path string, executable bool) (*os.File, error) {
	base := root
	if strings.HasPrefix(path, "proc/") {
		base += "proc"
		path = strings.TrimPrefix(path, "proc/")
	}
	dir, err := os.Open(base)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	fd, err := unix.Openat2(int(dir.Fd()), path, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV | unix.RESOLVE_BENEATH})
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err == nil && executable && info.Mode().IsRegular() && info.Mode()&0111 != 0 {
		return f, nil
	}
	defer f.Close()
	if err != nil || executable || !(info.Mode().IsRegular() || info.IsDir()) {
		return nil, os.ErrInvalid
	}
	return os.Open("/proc/self/fd/" + strconv.Itoa(fd))
}

func inspect(ctx context.Context, root string) []Resource {
	var out []Resource
	for _, p := range probes {
		r := Resource{Name: p.name, Dependency: "/" + p.bin, State: "unavailable", Reason: "unreadable"}
		bin, err := open(root, p.bin, true)
		if err == nil {
			bin.Close()
			r.Installed = new(true)
		} else if errors.Is(err, os.ErrNotExist) {
			r.Installed = new(false)
			r.State = "missing"
			r.Reason = "absent"
		}
		f, err := open(root, p.path, false)
		if err == nil {
			count, ok := countResources(ctx, f, p.name)
			f.Close()
			if ok {
				r.Count = &count
				if r.State != "missing" {
					r.State = "readonly"
					r.Reason = "observed"
				}
			} else if r.State != "missing" {
				r.Reason = "incomplete"
			}
		}
		out = append(out, r)
	}
	return out
}

func countResources(ctx context.Context, f *os.File, name string) (int, bool) {
	n := 0
	if name == "zfs" || name == "timers" {
		for {
			entries, err := f.ReadDir(256)
			if err == io.EOF {
				return n, true
			}
			if err != nil || ctx.Err() != nil {
				return 0, false
			}
			for _, e := range entries {
				if (name == "zfs" && e.IsDir()) || (name == "timers" && e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".timer")) {
					n++
				}
			}
		}
	}
	// 只统计主文件中的静态声明，不展开 include 或访问共享路径。
	const limit = 8 << 20
	reader := &io.LimitedReader{R: f, N: limit + 1}
	lines := bufio.NewScanner(reader)
	for lines.Scan() {
		if ctx.Err() != nil {
			return 0, false
		}
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasSuffix(line, "\\") {
			return 0, false
		}
		if name == "nfs" {
			if !strings.HasPrefix(line, "/") {
				return 0, false
			}
			n++
		} else if strings.HasPrefix(line, "[") {
			if !strings.HasSuffix(line, "]") || len(line) <= 2 {
				return 0, false
			}
			if !strings.EqualFold(strings.TrimSpace(line[1:len(line)-1]), "global") {
				n++
			}
		} else if !strings.HasPrefix(line, ";") && !strings.Contains(line, "=") {
			return 0, false
		}
	}
	return n, lines.Err() == nil && reader.N > 0
}
