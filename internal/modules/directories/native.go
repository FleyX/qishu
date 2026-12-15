package directories

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const flags = unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_RDONLY | unix.O_CLOEXEC

type stat struct {
	Permissions
	Mount, Inode uint64
	Changed      unix.StatxTimestamp
	Device       string
}
type node struct {
	stat
	Source, Evidence string
	ACLUnknown       bool
}

func metadata(fd int) (stat, string) {
	var s unix.Statx_t
	const mask = unix.STATX_TYPE | unix.STATX_NLINK | unix.STATX_INO | unix.STATX_MNT_ID | unix.STATX_UID | unix.STATX_GID | unix.STATX_MODE | unix.STATX_CTIME
	if unix.Statx(fd, "", unix.AT_EMPTY_PATH, mask, &s) != nil || s.Mask&mask != mask {
		return stat{}, "unsafe"
	}
	// 固定描述符后仍可能增加硬链接，改权前后都要复核。
	if s.Mode&unix.S_IFMT == unix.S_IFREG && (s.Nlink != 1 || s.Mode&07000 != 0) {
		return stat{}, "protected"
	}
	n := stat{Permissions{int(s.Uid), int(s.Gid), octal(uint32(s.Mode) & 07777)}, s.Mnt_id, s.Ino, s.Ctime, fmt.Sprintf("%d:%d", s.Dev_major, s.Dev_minor)}
	for _, kind := range []string{"access", "default"} {
		_, e := unix.Fgetxattr(fd, "system.posix_acl_"+kind, nil)
		if e == nil {
			return n, "acl"
		}
		if e != unix.ENODATA {
			return n, "unverified"
		}
	}
	return n, "ok"
}

func openDirectory(p string) (int, error) {
	return unix.Openat2(unix.AT_FDCWD, p, &unix.OpenHow{Flags: flags, Resolve: unix.RESOLVE_NO_SYMLINKS})
}

func openTarget(ctx context.Context, q Request) (int, node, string) {
	p := q.Path
	if q.Action == "create" {
		p = filepath.Dir(p)
	}
	fd, e := openDirectory(p)
	if e != nil {
		return -1, node{}, "unsafe"
	}
	reject := func() (int, node, string) { unix.Close(fd); return -1, node{}, "unsafe" }
	s, c := metadata(fd)
	if c == "unsafe" {
		return reject()
	}
	b, e := os.ReadFile("/proc/self/mountinfo")
	if e != nil {
		return reject()
	}
	n, ok := checkMount(ctx, s, p, string(b), q.Action == "grant" || q.Action == "browse" || q.Action == "search" || q.Action == "download")
	if !ok {
		return reject()
	}
	if n.ACLUnknown && c == "ok" {
		c = "unverified"
	}
	if q.Action == "create" {
		// 从创建到打开之间没有原子 mkdir+open，父目录必须不可被普通账户替换条目。
		if c != "ok" {
			return fd, n, c
		}
		if s.UID != 0 || bits(s.Mode)&0022 != 0 {
			return reject()
		}
		var st unix.Stat_t
		if unix.Fstatat(fd, filepath.Base(q.Path), &st, unix.AT_SYMLINK_NOFOLLOW) != unix.ENOENT {
			return reject()
		}
	}
	return fd, n, c
}

var dataset = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]*(/[A-Za-z0-9_.:-]+)*$`)

func checkMount(ctx context.Context, s stat, p, info string, allowReadOnly bool) (node, bool) {
	var n node
	for line := range strings.Lines(info) {
		f := strings.Fields(line)
		if len(f) < 10 || f[0] != strconv.FormatUint(s.Mount, 10) {
			continue
		}
		// 同一设备的根挂载若有别名，无法排除 / 等系统树被绑定到数据路径。
		for entry := range strings.Lines(info) {
			other := strings.Fields(entry)
			if len(other) >= 5 && other[2] == s.Device && other[3] == "/" && other[0] != f[0] {
				return node{}, false
			}
		}
		point := f[4]
		options, _, _ := strings.Cut(f[5], ",")
		if f[2] != s.Device || f[3] != "/" || point != "/" && point != p && !strings.HasPrefix(p, point+"/") || options != "rw" && !(allowReadOnly && options == "ro") || f[len(f)-4] != "-" {
			return node{}, false
		}
		source := f[len(f)-2]
		n = node{s, source, line, false}
		switch f[len(f)-3] {
		case "ext4", "xfs":
			if !strings.HasPrefix(source, "/dev/") || strings.HasPrefix(s.Device, "0:") {
				return node{}, false
			}
		case "zfs":
			if !dataset.MatchString(source) || !dataPath(point) {
				return node{}, false
			}
			cmd := exec.CommandContext(ctx, "/usr/sbin/zfs", "list", "-H", "-p", "-t", "filesystem", "-o", "name,guid,createtxg,mounted,mountpoint,acltype", source)
			cmd.Env = []string{"LC_ALL=C"}
			out, e := cmd.Output()
			valid, posix := zfsIdentity(source, point, out)
			if e != nil || !valid {
				return node{}, false
			}
			n.ACLUnknown = !posix
			n.Evidence += string(out)
		default:
			return node{}, false
		}
		return n, true
	}
	return node{}, false
}

func zfsIdentity(source, point string, out []byte) (bool, bool) {
	parts := strings.Split(strings.TrimSuffix(string(out), "\n"), "\t")
	if len(parts) != 6 || parts[0] != source || parts[3] != "yes" || parts[4] != point {
		return false, false
	}
	for _, id := range parts[1:3] {
		if v, e := strconv.ParseUint(id, 10, 64); e != nil || v == 0 {
			return false, false
		}
	}
	return true, parts[5] == "posix" || parts[5] == "posixacl"
}
