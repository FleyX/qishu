package directories

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func (q Request) FullPath() string {
	if q.Relative == "" {
		return q.Path
	}
	return q.Path + "/" + q.Relative
}
func (q Request) FileWrite() bool {
	if q.Editor() || q.Transfer() || q.archiveAction() {
		return true
	}
	switch q.Action {
	case "upload", "download", "newFile", "newDirectory", "move", "permissions":
		return true
	}
	return false
}
func (q Request) validWrite() bool {
	if len(q.Revision) != 26 || (!q.archiveAction() && !key.MatchString(q.Identity)) || !dataPath(q.FullPath()) || !fileNameOK(q.Relative) || !fileNameOK(q.Destination) || q.Proof != "" && !key.MatchString(q.Proof) || q.Confirmed != (q.Ticket != "") || q.Confirmed && len(q.Ticket) != 26 {
		return false
	}
	b := Request{Action: q.Action, Path: q.Path, Relative: q.Relative, Identity: q.Identity, Revision: q.Revision, Proof: q.Proof, Ticket: q.Ticket, Confirmed: q.Confirmed}
	if q.Editor() {
		return q.validEditor(b)
	}
	if q.Action == "upload" || q.Action == "download" {
		if q.Size < 0 || q.Size > 1<<53-1 {
			return false
		}
		b.Size = q.Size
		if q.Action == "download" {
			return q.Relative != "" && !q.Confirmed && q == b
		}
		if q.Conflict != "skip" && q.Conflict != "rename" && q.Conflict != "overwrite" {
			return false
		}
		b.Conflict = q.Conflict
	}
	if q.archiveAction() {
		return q.validArchive(b)
	}
	if q.Action == "permissions" {
		b.User, b.Group, b.Mode = q.User, q.Group, q.Mode
		if q.Scope == "all" {
			b.Scope, b.FileMode, b.Step, b.Discard, b.Target = q.Scope, q.FileMode, q.Step, q.Discard, q.Target
			if !mode.MatchString(q.FileMode) || bits(q.FileMode) > 0777 || q.Confirmed && q.Target != q.FullPath() || !q.Confirmed && (q.Target != "" || q.Step) {
				return false
			}
		}
		return b == q && mode.MatchString(q.Mode)
	}
	b.Destination = q.Destination
	if q.Transfer() {
		b.DestinationRoot, b.DestinationRevision, b.DestinationProof = q.DestinationRoot, q.DestinationRevision, q.DestinationProof
		dst := q.DestinationRoot + "/" + q.Destination
		return b == q && q.Relative != "" && fileNameOK(q.DestinationRoot) && dataPath(q.DestinationRoot) && dataPath(dst) && q.DestinationRoot != "/mnt" && q.DestinationRoot != "/srv" && q.DestinationRoot != "/media" && len(q.DestinationRevision) == 26 && (q.DestinationProof == "" || key.MatchString(q.DestinationProof)) && !strings.HasPrefix(dst+"/", q.FullPath()+"/")
	}
	if !dataPath(q.Path + "/" + q.Destination) {
		return false
	}
	if q.Action == "move" {
		return b == q && q.Relative != "" && q.Destination != q.Relative
	}
	if strings.Contains(q.Destination, "/") || !dataPath(q.FullPath()+"/"+q.Destination) {
		return false
	}
	if q.Proof != "" {
		b.User, b.Group, b.Mode, b.DefaultIDs = q.User, q.Group, q.Mode, q.DefaultIDs
		if q.User == "" || q.Group == "" || q.DefaultIDs == "" || !mode.MatchString(q.Mode) || (q.Action == "newFile" || q.Action == "upload") && bits(q.Mode) > 0777 {
			return false
		}
	}
	return b == q
}

func trustedParent(s stat) bool {
	return s.UID == unix.Geteuid() && bits(s.Mode)&0022 == 0
}

// 改权也要求父目录链不可被普通用户改名，目标本身可以由普通用户持有。
func (m *Manager) walkWrite(ctx context.Context, q Request, rel string, trusted bool) (int, node, string) {
	fd, n, c := m.open(ctx, q)
	if fd < 0 {
		return -1, node{}, "unsafe"
	}
	reject := func() (int, node, string) { unix.Close(fd); return -1, node{}, "unsafe" }
	if c != "ok" || n.ACLUnknown || q.Proof == "" || rootProof(fd, n) != q.Proof {
		return reject()
	}
	if (trusted || rel != "") && !trustedParent(n.stat) {
		return reject()
	}
	if rel == "" {
		return fd, n, "ok"
	}
	parts := strings.Split(rel, "/")
	for i, name := range parts {
		next, dir, s, code := child(fd, name)
		unix.Close(fd)
		fd = next
		if code != "ok" || s.Mount != n.Mount || !dir && (trusted || i < len(parts)-1 || q.Scope != "" || bits(q.Mode) > 0777) {
			return reject()
		}
		n.Evidence += fmt.Sprintf("|%v", n.stat)
		n.stat = s
		if (trusted || i < len(parts)-1) && !trustedParent(n.stat) {
			return reject()
		}
	}
	return fd, n, "ok"
}
func matches(fd int, q Request) bool {
	var s unix.Stat_t
	return unix.Fstat(fd, &s) == nil && childIdentity(q, q.Relative, s) == q.Identity
}
func (m *Manager) checked(ctx context.Context, q Request, after bool) (int, node, string) {
	if q.Action != "permissions" {
		return m.open(ctx, q)
	}
	fd, n, c := m.walkWrite(ctx, q, q.Relative, false)
	if fd >= 0 && !after && q.Scope != "" && !trustedParent(n.stat) {
		unix.Close(fd)
		return -1, node{}, "unsafe"
	}
	if fd >= 0 && !after && !matches(fd, q) {
		unix.Close(fd)
		return -1, node{}, "stale"
	}
	return fd, n, c
}

func parent(rel string) string { dir, _ := filepath.Split(rel); return strings.TrimSuffix(dir, "/") }

func (m *Manager) arrange(ctx context.Context, f Frame, q Request, g grant) Result {
	unsafe := Result{Code: "unsafe"}
	stale := Result{Code: "stale"}
	unknown := Result{Code: "unknown"}
	moving := q.Action == "move"
	rel := q.Relative
	if moving {
		rel = parent(rel)
	}
	src, n, c := m.walkWrite(ctx, q, rel, true)
	if c != "ok" {
		return unsafe
	}
	defer unix.Close(src)
	dst := src
	name := filepath.Base(q.Destination)
	base := baseline{Frame: f, Node: n}
	r := Result{Source: n.Source}
	var original stat
	var destination node
	if moving {
		var d node
		dst, d, c = m.walkWrite(ctx, q, parent(q.Destination), true)
		if c != "ok" {
			return unsafe
		}
		defer unix.Close(dst)
		pin, dir, s, code := child(src, filepath.Base(q.Relative))
		if pin >= 0 {
			defer unix.Close(pin)
		}
		if code != "ok" || !matches(pin, q) || s.Mount != d.Mount || dir && !mountFree(pin) {
			return stale
		}
		destination = d
		original = s
		base.Node.Evidence += fmt.Sprintf("|%v|%v", d, s)
		base.Next = s.Permissions
		r.Current = &s.Permissions
	} else {
		if !matches(src, q) {
			return stale
		}
		uid, gid, ok := m.resolve(q.User, q.Group)
		if !ok || uid < 0 || gid < 0 || fmt.Sprintf("%d:%d", uid, gid) != q.DefaultIDs {
			return Result{Code: "identity"}
		}
		base.Next = Permissions{uid, gid, octal(bits(q.Mode))}
	}
	r.Next = &base.Next
	var st unix.Stat_t
	if unix.Fstatat(dst, name, &st, unix.AT_SYMLINK_NOFOLLOW) != unix.ENOENT {
		return unsafe
	}
	if !q.Confirmed {
		return m.issue(f, base, r)
	}
	if base != g.base || ctx.Err() != nil || !time.Now().Before(g.expires) {
		return stale
	}
	check, cur, code := m.walkWrite(ctx, q, rel, true)
	if check >= 0 {
		defer unix.Close(check)
	}
	if code != "ok" || cur != n || ctx.Err() != nil || !time.Now().Before(g.expires) {
		return stale
	}
	target := q.Destination
	if moving {
		again, actual, status := m.walkWrite(ctx, q, parent(q.Destination), true)
		if again >= 0 {
			defer unix.Close(again)
		}
		if status != "ok" || actual != destination {
			return stale
		}
		pin, dir, current, status := child(src, filepath.Base(q.Relative))
		if pin >= 0 {
			defer unix.Close(pin)
		}
		if status != "ok" || current != original || dir && !mountFree(pin) || ctx.Err() != nil || !time.Now().Before(g.expires) {
			return stale
		}
		if unix.Renameat2(src, filepath.Base(q.Relative), dst, name, unix.RENAME_NOREPLACE) != nil {
			return Result{Code: "failed"}
		}
	} else {
		target = strings.TrimPrefix(q.Relative+"/"+name, "/")
		var fd int
		var err error
		if q.Action == "newDirectory" {
			if unix.Mkdirat(dst, name, 0700) != nil {
				return Result{Code: "failed"}
			}
			fd, err = unix.Openat2(dst, name, &unix.OpenHow{Flags: flags, Resolve: confined})
		} else {
			fd, err = unix.Openat(dst, name, unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDWR, 0600)
		}
		if err != nil {
			return unknown
		}
		defer unix.Close(fd)
		original, c = metadata(fd)
		if c != "ok" || original.Mount != n.Mount || original.UID != unix.Geteuid() {
			return unknown
		}
		next := base.Next
		if unix.Fchown(fd, next.UID, next.GID) != nil {
			return Result{Code: "partial"}
		}
		if s, code := metadata(fd); code != "ok" || s.UID != next.UID || s.GID != next.GID || bits(s.Mode)&0777 != bits(original.Mode)&0777 {
			return unknown
		}
		if unix.Fchmod(fd, bits(next.Mode)) != nil {
			return Result{Code: "partial"}
		}
	}
	probe, after, c := m.walkWrite(ctx, q, target, false)
	if probe >= 0 {
		defer unix.Close(probe)
	}
	if c != "ok" || after.Inode != original.Inode || after.Mount != original.Mount || after.Permissions != base.Next {
		return unknown
	}
	return Result{Code: "ok", Current: &after.Permissions}
}

// 目录改名会连带改变内部挂载点路径，仅检查目录自身的挂载编号不够。
func mountFree(fd int) bool {
	p, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd))
	if err != nil || !filepath.IsAbs(p) {
		return false
	}
	info, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil || len(info) == 0 {
		return false
	}
	escaped := strings.NewReplacer("\\", `\134`, " ", `\040`, "\t", `\011`, "\n", `\012`).Replace(p)
	for line := range strings.Lines(string(info)) {
		fields := strings.Fields(line)
		if len(fields) < 10 || strings.HasPrefix(fields[4]+"/", escaped+"/") {
			return false
		}
	}
	return true
}
