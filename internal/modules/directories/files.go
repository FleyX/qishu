package directories

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

type Root struct {
	DefaultIDs string `json:"defaultIDs,omitempty"`
	Path       string `json:"path"`
	Revision   string `json:"revision"`
	User       string `json:"user"`
	Group      string `json:"group"`
	Mode       string `json:"mode"`
	FileMode   string `json:"fileMode"`
}

type Entry struct {
	Permissions
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	Identity string `json:"identity,omitempty"`
}

func fileNameOK(name string) bool {
	return utf8.ValidString(name) && !strings.ContainsRune(name, utf8.RuneError)
}

func (q Request) validFiles() bool {
	base := Request{Path: q.Path, Action: q.Action, Revision: q.Revision}
	if q.Revision != "" && len(q.Revision) != 26 {
		return false
	}
	switch q.Action {
	case "grant":
		base.User, base.Group, base.Mode, base.FileMode, base.Ticket, base.Confirmed = q.User, q.Group, q.Mode, q.FileMode, q.Ticket, q.Confirmed
		return base == q && q.User != "" && q.Group != "" && mode.MatchString(q.Mode) && mode.MatchString(q.FileMode) && bits(q.FileMode) <= 0777 && (q.Confirmed && len(q.Ticket) == 26 || !q.Confirmed && q.Ticket == "")
	case "revoke":
		base.Confirmed = true
		return base == q && q.Revision != ""
	case "search":
		base.Relative, base.Identity, base.Proof, base.Filter, base.Confirmed = q.Relative, q.Identity, q.Proof, q.Filter, true
		return base == q && q.Revision != "" && key.MatchString(q.Identity) && (q.Proof == "" || key.MatchString(q.Proof)) &&
			(q.Relative == "" || fileNameOK(q.Relative) && dataPath(q.Path+"/"+q.Relative)) && q.Filter.valid()
	case "browse":
		base.Relative, base.Identity, base.Offset, base.Proof = q.Relative, q.Identity, q.Offset, q.Proof
		if base != q || q.Revision == "" || q.Offset < 0 || q.Offset%100 != 0 || q.Offset > 10000000 || q.Proof != "" && !key.MatchString(q.Proof) {
			return false
		}
		if q.Relative == "" {
			return q.Identity == ""
		}
		return key.MatchString(q.Identity) && fileNameOK(q.Relative) && dataPath(q.Path+"/"+q.Relative)
	}
	return false
}

// 挂载唯一编号只在同一次开机期间有效。缺少创建时间时不能排除 inode 重用。
func rootProof(fd int, n node) string {
	var s unix.Statx_t
	const mask = unix.STATX_BTIME | unix.STATX_MNT_ID_UNIQUE | unix.STATX_INO
	boot, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if e != nil || len(boot) != 37 || unix.Statx(fd, "", unix.AT_EMPTY_PATH, mask, &s) != nil || s.Mask&mask != mask {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%s:%d:%d:%v:%s:%s", boot, s.Mnt_id, s.Ino, s.Btime, n.Device, n.Source)))
}

func childIdentity(q Request, relative string, s unix.Stat_t) string {
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%s:%s:%d:%d:%v", q.Revision, relative, s.Dev, s.Ino, s.Ctim)))
}

const confined = unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV

func (m *Manager) openBrowse(ctx context.Context, q Request) (*os.File, unix.Stat_t) {
	var s unix.Stat_t
	fd, n, _ := m.open(ctx, q)
	if fd < 0 {
		return nil, s
	}
	defer unix.Close(fd)
	if q.Proof == "" || rootProof(fd, n) != q.Proof {
		return nil, s
	}
	rel := q.Relative
	if rel == "" {
		rel = "."
	}
	dir, e := unix.Openat2(fd, rel, &unix.OpenHow{Flags: flags, Resolve: confined})
	if e != nil {
		return nil, s
	}
	if unix.Fstat(dir, &s) != nil || (q.Relative != "" || q.Action == "search") && childIdentity(q, q.Relative, s) != q.Identity {
		unix.Close(dir)
		return nil, s
	}
	return os.NewFile(uintptr(dir), rel), s
}

func (m *Manager) browse(ctx context.Context, q Request) Result {
	stale := Result{Code: "stale"}
	dir, before := m.openBrowse(ctx, q)
	if dir == nil {
		return stale
	}
	defer dir.Close()
	for i := 0; i < q.Offset; i += 100 {
		if ctx.Err() != nil {
			return stale
		}
		names, e := dir.Readdirnames(100)
		if e != nil || len(names) != 100 {
			return stale
		}
	}
	names, e := dir.Readdirnames(101)
	if e != nil && e != io.EOF {
		return Result{Code: "unsafe"}
	}
	r := Result{Code: "ok", Identity: childIdentity(q, q.Relative, before), More: len(names) > 100, Current: &Permissions{int(before.Uid), int(before.Gid), octal(before.Mode & 07777)}}
	for _, name := range names[:min(100, len(names))] {
		if ctx.Err() != nil {
			return stale
		}
		relative := name
		if q.Relative != "" {
			relative = q.Relative + "/" + name
		}
		if !fileNameOK(name) || !dataPath(q.Path+"/"+relative) {
			continue
		}
		item, e := q.entry(int(dir.Fd()), name, relative)
		if e == unix.EXDEV {
			continue
		}
		if e != nil {
			return stale
		}
		r.Entries = append(r.Entries, item)
	}
	again, after := m.openBrowse(ctx, q)
	if again == nil {
		return stale
	}
	again.Close()
	if ctx.Err() != nil || before.Dev != after.Dev || before.Ino != after.Ino || before.Ctim != after.Ctim {
		return stale
	}
	return r
}

func (q Request) entry(parent int, name, relative string) (Entry, error) {
	// O_PATH 只取链接自身属性，禁止跨挂载，连挂载根的属性也不返回。
	fd, e := unix.Openat2(parent, name, &unix.OpenHow{Flags: unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC, Resolve: confined})
	if e != nil {
		return Entry{}, e
	}
	var s unix.Stat_t
	e = unix.Fstat(fd, &s)
	unix.Close(fd)
	if e != nil {
		return Entry{}, e
	}
	item := Entry{Name: name, Size: s.Size, Modified: s.Mtim.Sec*1000 + s.Mtim.Nsec/1000000, Permissions: Permissions{int(s.Uid), int(s.Gid), octal(s.Mode & 07777)}}
	switch s.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		item.Kind = "directory"
		item.Identity = childIdentity(q, relative, s)
	case unix.S_IFLNK:
		item.Kind = "link"
	case unix.S_IFREG:
		item.Kind = "file"
		if s.Nlink == 1 {
			item.Identity = childIdentity(q, relative, s)
		}
	default:
		item.Kind = "special"
	}
	// 搜索复核也要辨认链接和特殊对象，响应前统一去掉内部身份。
	if q.Action == "search" && item.Identity == "" {
		item.Identity = childIdentity(q, relative, s)
	}
	return item, nil
}
