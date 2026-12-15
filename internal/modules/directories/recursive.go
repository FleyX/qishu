package directories

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"sort"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

type Summary struct {
	Path      string         `json:"path,omitempty"`
	Root      bool           `json:"root"`
	Changed   int            `json:"changed"`
	Skipped   int            `json:"skipped"`
	Reasons   map[string]int `json:"reasons"`
	Success   int            `json:"success"`
	Failed    int            `json:"failed"`
	Unknown   int            `json:"unknown"`
	Remaining int            `json:"remaining"`
	Failures  []string       `json:"failures,omitempty"`
	Stop      string         `json:"stop,omitempty"`
	Snapshot  string         `json:"snapshot,omitempty"`
}

type item struct {
	parent    *item
	name, rel string
	before    stat
	next      Permissions
	dir       bool
}

type plan struct {
	scanChild       func(int, string) (int, bool, stat, string)
	frame           Frame
	root            node
	uid, gid        int
	digest          [32]byte
	items           []*item
	report          Summary
	ticket          string
	until           time.Time
	seen, pathBytes int
}

func createSnapshot(ctx context.Context, name string) bool {
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "/usr/sbin/zfs", args...)
		cmd.Env = []string{"LC_ALL=C"}
		data, err := cmd.Output()
		return string(data), err
	}
	if _, e := run("snapshot", name); e != nil {
		return false
	}
	out, e := run("list", "-H", "-t", "snapshot", "-o", "name", name)
	return e == nil && out == name+"\n"
}

// 先用 O_PATH 核实类型，避免打开设备或管道。通过已固定的描述符重新打开。
func child(fd int, name string) (int, bool, stat, string) {
	const resolve = unix.RESOLVE_NO_XDEV | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_BENEATH
	pin, e := unix.Openat2(fd, name, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: resolve})
	if e == unix.EXDEV {
		return -1, false, stat{}, "mount"
	}
	if e == unix.ELOOP {
		return -1, false, stat{}, "link"
	}
	if e != nil {
		return -1, false, stat{}, "unsafe"
	}
	defer unix.Close(pin)
	var st unix.Stat_t
	if unix.Fstat(pin, &st) != nil {
		return -1, false, stat{}, "unsafe"
	}
	dir := st.Mode&unix.S_IFMT == unix.S_IFDIR
	if !dir && (st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Mode&07000 != 0) {
		return -1, false, stat{}, "protected"
	}
	f, e := unix.Open(fmt.Sprintf("/proc/self/fd/%d", pin), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if e != nil {
		return -1, false, stat{}, "unsafe"
	}
	s, c := metadata(f)
	if !dir && c == "ok" {
		if _, err := unix.Fgetxattr(f, "security.capability", nil); err != unix.ENODATA {
			c = "protected"
		}
	}
	return f, dir, s, c
}

func (p *plan) scan(ctx context.Context, fd int) bool {
	p.report = Summary{Path: p.frame.Query.FullPath(), Reasons: map[string]int{}}
	h := sha256.New()
	root := &item{dir: true, before: p.root.stat}
	if !p.walk(ctx, h, root, fd, 0) {
		return false
	}
	copy(p.digest[:], h.Sum(nil))
	p.report.Changed = len(p.items)
	p.report.Remaining = len(p.items)
	return true
}
func (p *plan) skip(reason string) {
	p.report.Skipped++
	p.report.Reasons[reason]++
}
func (p *plan) walk(ctx context.Context, h hash.Hash, it *item, fd, depth int) bool {
	if ctx.Err() != nil || depth > 128 {
		return false
	}
	q := p.frame.Query
	if it.dir && q.FileWrite() && !trustedParent(it.before) {
		p.skip("protected")
		return true
	}
	if it.dir {
		dup, e := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 0)
		if e != nil {
			return false
		}
		f := os.NewFile(uintptr(dup), "directory")
		names, e := f.Readdirnames(100001 - p.seen)
		f.Close()
		p.seen += len(names)
		if e != nil && e != io.EOF || p.seen > 100000 {
			return false
		}
		sort.Strings(names)
		for _, name := range names {
			if ctx.Err() != nil {
				return false
			}
			rel := it.rel + "/" + name
			p.pathBytes += len(rel)
			if p.pathBytes > 32<<20 {
				return false
			}
			fmt.Fprintf(h, "%q ", rel)
			if !utf8.ValidString(name) || q.FileWrite() && !fileNameOK(name) || !dataPath(q.FullPath()+rel) {
				p.skip("protected")
				continue
			}
			sub, dir, s, c := p.scanChild(fd, name)
			fmt.Fprintf(h, "%v %t %s ", s, dir, c)
			if c != "ok" {
				if sub >= 0 {
					unix.Close(sub)
				}
				if c == "unsafe" {
					return false
				}
				p.skip(c)
				continue
			}
			ok := s.Mount == p.root.Mount && p.walk(ctx, h, &item{parent: it, name: name, rel: rel, before: s, dir: dir}, sub, depth+1)
			unix.Close(sub)
			if !ok {
				return false
			}
		}
	}
	if it.dir && (q.Scope == "files" || depth == 0 && q.Scope != "all") || !it.dir && q.Scope == "directories" {
		return true
	}
	a, b := q.Mode, q.Remove
	if !it.dir {
		a, b = q.FileMode, q.FileRemove
	}
	it.next = it.before.Permissions
	if q.User != "" {
		it.next.UID = p.uid
	}
	if q.Group != "" {
		it.next.GID = p.gid
	}
	v := bits(a) | bits(it.before.Mode)&05000
	if q.Action == "adjust" {
		v = (bits(it.before.Mode) | v) &^ bits(b)
	}
	it.next.Mode = octal(v)
	if it.next == it.before.Permissions {
		p.skip("unchanged")
		return true
	}
	if depth == 0 {
		p.report.Root = true
	}
	// 子项优先，避免父目录权限变更破坏后续核验。
	p.items = append(p.items, it)
	return true
}

func (m *Manager) continuePlan(p *plan) Result {
	report := p.report
	report.Failures = append([]string(nil), report.Failures...)
	if len(p.items) == 0 {
		code := "ok"
		if report.Failed != 0 {
			code = "partial"
		}
		return Result{Code: code, Summary: &report}
	}
	p.ticket = rand.Text()
	p.until = time.Now().Add(time.Minute)
	m.active = p
	return Result{Code: "more", Ticket: p.ticket, Summary: &report}
}

// 对每一级重新检查 ACL 和 inode，不能只验证最后一个名字。
func (it *item) reopen(root int) (int, bool) {
	if it.parent == nil {
		fd, e := unix.FcntlInt(uintptr(root), unix.F_DUPFD_CLOEXEC, 0)
		return fd, e == nil
	}
	parent, ok := it.parent.reopen(root)
	if !ok {
		return -1, false
	}
	defer unix.Close(parent)
	fd, dir, s, c := child(parent, it.name)
	if c != "ok" || dir != it.dir || s != it.before {
		if fd >= 0 {
			unix.Close(fd)
		}
		return -1, false
	}
	return fd, true
}
func (m *Manager) step(ctx context.Context, f Frame) Result {
	p := m.active
	ticket := f.Query.Ticket
	discard := f.Query.Discard
	f.Query.Discard = false
	f.Query.Ticket = ""
	f.Query.Target = ""
	f.Query.Confirmed = false
	f.Query.Step = false
	if p == nil || p.frame != f || ticket != p.ticket || !time.Now().Before(p.until) {
		return Result{Code: "stale"}
	}
	m.active = nil
	if discard {
		return Result{Code: "ok"}
	}
	q := f.Query
	it := p.items[0]
	stop := func(reason string) Result {
		if q.FileWrite() && len(p.report.Failures) < 10 {
			p.report.Failures = append(p.report.Failures, q.FullPath()+it.rel)
		}
		p.report.Stop = reason
		return Result{Code: reason, Summary: &p.report}
	}
	uid, gid, valid := m.resolve(q.User, q.Group)
	if !valid || q.User != "" && uid != p.uid || q.Group != "" && gid != p.gid {
		return stop("identity")
	}
	root, n, c := m.checked(ctx, q, false)
	if root < 0 {
		return stop("stale")
	}
	defer unix.Close(root)
	if n != p.root || c != "ok" {
		return stop("stale")
	}
	fd, ok := it.reopen(root)
	if !ok {
		return stop("stale")
	}
	defer unix.Close(fd)
	if s, c := metadata(fd); s != it.before || c != "ok" || ctx.Err() != nil {
		return stop("stale")
	}
	p.items = p.items[1:]
	p.report.Remaining--
	next := it.next
	var e error
	if next.UID != it.before.UID || next.GID != it.before.GID {
		e = unix.Fchown(fd, next.UID, next.GID)
		if e == nil {
			if s, c := metadata(fd); c != "ok" || s.UID != next.UID || s.GID != next.GID || bits(s.Mode)&0777 != bits(it.before.Mode)&0777 {
				p.report.Unknown++
				return stop("unknown")
			}
		}
	}
	if e == nil {
		e = m.change(fd, bits(next.Mode))
	}
	after, c := metadata(fd)
	it.before = after
	check, checked, code := m.checked(ctx, q, it.parent == nil)
	verified := false
	if check >= 0 {
		defer unix.Close(check)
		if code == "ok" && checked.Source == n.Source && checked.Evidence == n.Evidence && checked.Mount == n.Mount && checked.Inode == n.Inode && (it.parent == nil && checked.stat == after || it.parent != nil && checked == n) {
			if probe, ok := it.reopen(check); ok {
				unix.Close(probe)
				verified = true
			}
		}
	}
	if c != "ok" || !verified || e == nil && after.Permissions != next {
		p.report.Unknown++
		return stop("unknown")
	}
	if e != nil {
		p.report.Failed++
		if len(p.report.Failures) < 10 {
			p.report.Failures = append(p.report.Failures, q.FullPath()+it.rel)
		}
	} else {
		p.report.Success++
	}
	return m.continuePlan(p)
}
