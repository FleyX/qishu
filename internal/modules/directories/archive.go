package directories

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const vaultName = ".qishu-recovery"
const marker = "user.qishu.recovery.v1"

type policy struct {
	Days     int    `json:"days"`
	Versions int    `json:"versions"`
	Root     uint64 `json:"root"`
	Vault    uint64 `json:"vault"`
}
type Record struct {
	ID       string `json:"id"`
	Relative string `json:"relative"`
	History  bool   `json:"history"`
	Created  int64  `json:"created"`
	Size     int64  `json:"size"`
	Digest   string `json:"digest"`
}
type Archive struct {
	Days         int      `json:"days"`
	Versions     int      `json:"versions"`
	TrashBytes   int64    `json:"trashBytes"`
	HistoryBytes int64    `json:"historyBytes"`
	Count        int      `json:"count"`
	Selected     int      `json:"selected"`
	Records      []Record `json:"records"`
}

func (q Request) StrongDelete() bool {
	switch q.Action {
	case "destroy", "purge", "emptyTrash", "clearHistory", "prune":
		return true
	}
	return false
}
func (q Request) archiveAction() bool {
	switch q.Action {
	case "archive", "trash", "restore", "retention":
		return true
	}
	return q.StrongDelete()
}
func validPolicy(days, versions int) bool {
	return days >= 1 && days <= 3650 && versions >= 1 && versions <= 1000
}
func (q Request) validArchive(b Request) bool {
	if q.StrongDelete() && q.Confirmed {
		b.Target = q.FullPath()
	}
	switch q.Action {
	case "trash", "destroy":
		if q.Relative == "" || !key.MatchString(q.Identity) {
			return false
		}
	case "restore", "purge":
		if q.Relative == "" || q.Identity != "" || !recordID.MatchString(q.Record) {
			return false
		}
		b.Record = q.Record
	default:
		if q.Relative != "" || q.Identity != "" {
			return false
		}
		if q.Action == "archive" {
			if q.Confirmed || q.Offset < 0 || q.Offset%5 != 0 {
				return false
			}
			b.Offset = q.Offset
		}
		if q.Action == "retention" {
			if !validPolicy(q.Days, q.Versions) {
				return false
			}
			b.Days, b.Versions = q.Days, q.Versions
		}
	}
	return b == q
}

var recordID = regexp.MustCompile("^[A-Z2-7]{26}$")

func readMark(fd int, v any) bool {
	var b [8192]byte
	n, e := unix.Fgetxattr(fd, marker, b[:])
	// 零值也是合法的类别和大小，必须区分缺失、null 和显式零值。
	var fields map[string]jsontext.Value
	if e != nil || json.Unmarshal(b[:n], &fields) != nil {
		return false
	}
	var required []string
	switch v.(type) {
	case *policy:
		required = []string{"root", "vault", "days", "versions"}
	case *Record:
		required = []string{"id", "relative", "history", "created", "size", "digest"}
	default:
		return false
	}
	for _, k := range required {
		if kind := fields[k].Kind(); kind == 0 || kind == 'n' {
			return false
		}
	}
	return json.Unmarshal(b[:n], v, json.RejectUnknownMembers(true)) == nil
}
func writeMark(fd int, v any, flag int) bool {
	b, e := json.Marshal(v)
	return e == nil && unix.Fsetxattr(fd, marker, b, flag) == nil && unix.Fsync(fd) == nil
}
func privateDir(parent int, name string, create bool) int {
	if create && unix.Mkdirat(parent, name, 0700) != nil {
		return -1
	}
	fd, e := unix.Openat2(parent, name, &unix.OpenHow{Flags: flags, Resolve: confined})
	if e != nil {
		return -1
	}
	s, c := metadata(fd)
	if c != "ok" || s.UID != unix.Geteuid() || bits(s.Mode)&07777 != 0700 && bits(s.Mode) != 02700 {
		unix.Close(fd)
		return -1
	}
	return fd
}
func names(fd int) ([]string, bool) {
	d, e := unix.Openat2(fd, ".", &unix.OpenHow{Flags: flags, Resolve: confined})
	if e != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(d), ".")
	defer f.Close()
	list, e := f.Readdirnames(10001)
	slices.Sort(list)
	return list, (e == nil || e == io.EOF) && len(list) <= 10000
}

// 先对整棵树取证，再按同一顺序逐项复核。禁止用递归删除接管新增条目。
type member struct {
	name string
	info stat
	dir  bool
}
type archiveTree struct {
	items []member
	size  int64
}

func (t *archiveTree) scan(ctx context.Context, p int, name, rel, full string, depth int) bool {
	if ctx.Err() != nil || depth > 64 || len(t.items) >= 10000 || !fileNameOK(name) || !dataPath(full) {
		return false
	}
	fd, dir, s, c := child(p, name)
	if fd >= 0 {
		defer unix.Close(fd)
	}
	if c != "ok" {
		return false
	}
	if dir {
		if !trustedParent(s) {
			return false
		}
		list, ok := names(fd)
		if !ok {
			return false
		}
		for _, n := range list {
			if !t.scan(ctx, fd, n, rel+"/"+n, full+"/"+n, depth+1) {
				return false
			}
		}
	} else {
		var st unix.Stat_t
		if unix.Fstat(fd, &st) != nil {
			return false
		}
		t.size += st.Size
	}
	after, code := metadata(fd)
	if code != "ok" || after != s {
		return false
	}
	t.items = append(t.items, member{rel, s, dir})
	return true
}
func (t archiveTree) digest() string {
	h := sha256.New()
	for _, v := range t.items {
		// 重启后挂载编号和设备号可能变化。访问时另行验证当前根和挂载。
		v.info.Mount, v.info.Device = 0, ""
		fmt.Fprintf(h, "%q:%v:%t\n", v.name, v.info, v.dir)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}
func (t archiveTree) remove(ctx context.Context, p int, name string, allowed func() bool) bool {
	for _, v := range t.items {
		if ctx.Err() != nil {
			return false
		}
		path := name + v.name
		fd, dir, s, c := child(p, path)
		if fd >= 0 {
			unix.Close(fd)
		}
		flag := 0
		if dir {
			flag = unix.AT_REMOVEDIR
			s.Changed = v.info.Changed
		}
		if c != "ok" || dir != v.dir || s != v.info || !allowed() || unix.Unlinkat(p, path, flag) != nil {
			return false
		}
	}
	return unix.Fsync(p) == nil
}

type vault struct {
	fd      int
	root    int
	current func() bool
	valid   func() bool
	policy
	records []Record
}

// 改名会改变 ctime，目录绑定只比较挂载、设备和 inode，并重新检查目录权限。
func sameDirectory(a, b int) bool {
	x, c := metadata(a)
	y, k := metadata(b)
	return c == "ok" && k == "ok" && x.Mount == y.Mount && x.Device == y.Device && x.Inode == y.Inode
}
func (m *Manager) currentDir(ctx context.Context, q Request, rel string, fd int) bool {
	fresh, _, c := m.walkWrite(ctx, q, rel, true)
	if fresh < 0 {
		return false
	}
	defer unix.Close(fresh)
	return c == "ok" && sameDirectory(fd, fresh)
}
func privateBinding(parent int, name string, fd int) bool {
	fresh := privateDir(parent, name, false)
	if fresh < 0 {
		return false
	}
	defer unix.Close(fresh)
	return sameDirectory(fd, fresh)
}
func (v vault) bound(d int, id string) bool {
	return v.current() && (v.fd < 0 || privateBinding(v.root, vaultName, v.fd)) && (d < 0 || privateBinding(v.fd, id, d))
}
func (v *vault) close() {
	if v.fd >= 0 {
		unix.Close(v.fd)
	}
}
func (v *vault) load(ctx context.Context, root int, n node, q Request, create bool) bool {
	v.policy = policy{30, 20, n.Inode, 0}
	var st unix.Stat_t
	missing := unix.Fstatat(root, vaultName, &st, unix.AT_SYMLINK_NOFOLLOW) == unix.ENOENT
	if missing && !create {
		v.fd = -1
		return true
	}
	v.fd = privateDir(root, vaultName, missing)
	if v.fd < 0 {
		return false
	}
	s, c := metadata(v.fd)
	if c != "ok" {
		return false
	}
	if missing {
		v.Vault = s.Inode
		return writeMark(v.fd, v.policy, unix.XATTR_CREATE) && unix.Fsync(root) == nil
	}
	if !readMark(v.fd, &v.policy) || v.Root != n.Inode || v.Vault != s.Inode || !validPolicy(v.Days, v.Versions) {
		return false
	}
	list, ok := names(v.fd)
	if !ok {
		return false
	}
	for _, id := range list {
		if ctx.Err() != nil || !recordID.MatchString(id) {
			return false
		}
		d := privateDir(v.fd, id, false)
		if d < 0 {
			return false
		}
		var r Record
		children, good := names(d)
		ok = good && slices.Equal(children, []string{"data"}) && readMark(d, &r) && r.ID == id && r.Created > 0 && r.Created <= 253402300799999 && r.Size >= 0 && key.MatchString(r.Digest) && fileNameOK(r.Relative) && dataPath(q.Path+"/"+r.Relative)
		unix.Close(d)
		if !ok {
			return false
		}
		v.records = append(v.records, r)
	}
	slices.SortFunc(v.records, func(a, b Record) int {
		if a.Created > b.Created {
			return -1
		}
		if a.Created < b.Created {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return true
}

// 同一毫秒内多次覆盖仍须按提交顺序保留。
func (v vault) timestamp() int64 {
	now := time.Now().UnixMilli()
	if len(v.records) > 0 && v.records[0].Created >= now {
		if v.records[0].Created >= 253402300799999 {
			return 0
		}
		return v.records[0].Created + 1
	}
	return now
}
func (v vault) selectRecords(q Request) (Archive, []Record) {
	a := Archive{Days: v.Days, Versions: v.Versions, Count: len(v.records)}
	seen := map[string]int{}
	var selected []Record
	cut := time.Now().Add(-time.Duration(v.Days) * 24 * time.Hour).UnixMilli()
	for i, r := range v.records {
		if i >= q.Offset && len(a.Records) < 5 {
			a.Records = append(a.Records, r)
		}
		expired := r.Created <= cut
		if r.History {
			a.HistoryBytes += r.Size
			seen[r.Relative]++
			expired = seen[r.Relative] > v.Versions
		} else {
			a.TrashBytes += r.Size
		}
		if q.Action == "prune" && expired || q.Action == "emptyTrash" && !r.History || q.Action == "clearHistory" && r.History || q.Record == r.ID && q.Relative == r.Relative {
			selected = append(selected, r)
		}
	}
	a.Selected = len(selected)
	return a, selected
}

// 预览与提交都从当前授权根重新构建清单，清理范围变化也使票据失效。
func (m *Manager) archive(ctx context.Context, f Frame, q Request, g grant) Result {
	unsafe, stale, unknown, ok := Result{Code: "unsafe"}, Result{Code: "stale"}, Result{Code: "unknown"}, Result{Code: "ok"}
	root, n, c := m.walkWrite(ctx, q, "", true)
	if root < 0 || c != "ok" {
		return unsafe
	}
	defer unix.Close(root)
	p := -1
	v := vault{fd: -1, root: root, current: func() bool {
		return m.currentDir(ctx, q, "", root) && (p < 0 || m.currentDir(ctx, q, parent(q.Relative), p))
	}, valid: func() bool { return ctx.Err() == nil && time.Now().Before(g.expires) }}
	defer v.close()
	if q.Action != "destroy" && !v.load(ctx, root, n, q, false) {
		return unsafe
	}
	a, selected := v.selectRecords(q)
	if q.Action == "archive" {
		again, current, _ := m.walkWrite(ctx, q, "", true)
		if again < 0 {
			return stale
		}
		unix.Close(again)
		if current != n || !v.bound(-1, "") || ctx.Err() != nil {
			return stale
		}
		return Result{Code: "ok", Archive: &a}
	}
	if q.Record != "" && len(selected) != 1 {
		return stale
	}
	// 预览和确认都先验证整个选区，避免已知损坏的批次只清理一部分。
	for _, r := range selected {
		d, _, ok := v.openRecord(ctx, q, r)
		if !ok {
			return unsafe
		}
		unix.Close(d)
	}
	base := baseline{Frame: f, Node: n}
	name := filepath.Base(q.Relative)
	var original archiveTree
	if q.Relative != "" && q.Action != "purge" {
		var pn node
		p, pn, c = m.walkWrite(ctx, q, parent(q.Relative), true)
		if c != "ok" {
			return unsafe
		}
		defer unix.Close(p)
		base.Node.Evidence += fmt.Sprintf("|%v", pn)
		if q.Action == "restore" && !selected[0].History {
			var st unix.Stat_t
			if unix.Fstatat(p, name, &st, unix.AT_SYMLINK_NOFOLLOW) != unix.ENOENT {
				return unsafe
			}
		} else {
			if !original.scan(ctx, p, name, "", q.FullPath(), 0) {
				return unsafe
			}
			fd, dir, _, code := child(p, name)
			if fd >= 0 {
				defer unix.Close(fd)
			}
			if code != "ok" || q.Action == "restore" && dir || q.Action != "restore" && !matches(fd, q) {
				return stale
			}
			base.Node.Evidence += original.digest()
		}
	}
	b, _ := json.Marshal([]any{v.policy, v.records, selected})
	base.Digest = sha256.Sum256(b)
	if !q.Confirmed {
		if q.Action == "destroy" || q.Action == "trash" {
			return m.issue(f, base, Result{})
		}
		return m.issue(f, base, Result{Archive: &a})
	}
	if base != g.base || !v.bound(-1, "") || ctx.Err() != nil || !time.Now().Before(g.expires) {
		return stale
	}
	if v.fd < 0 && (q.Action == "retention" || q.Action == "trash") && !v.load(ctx, root, n, q, true) {
		return unsafe
	}
	if !v.bound(-1, "") || !v.valid() {
		return stale
	}
	switch q.Action {
	case "retention":
		v.Days, v.Versions = q.Days, q.Versions
		if !writeMark(v.fd, v.policy, unix.XATTR_REPLACE) || !v.bound(-1, "") {
			return unknown
		}
	case "destroy", "trash":
		again, _, code := m.walkWrite(ctx, q, parent(q.Relative), true)
		if code != "ok" {
			return stale
		}
		defer unix.Close(again)
		var check archiveTree
		if !check.scan(ctx, again, name, "", q.FullPath(), 0) || original.digest() != check.digest() || !sameDirectory(p, again) || !v.bound(-1, "") || !v.valid() {
			return stale
		}
		if q.Action == "destroy" {
			if !original.remove(ctx, again, name, func() bool { return v.current() && v.valid() }) || !v.current() {
				return unknown
			}
			return ok
		}
		return v.trash(ctx, q, again, name, original)
	default:
		for _, r := range selected {
			if result := m.processRecord(ctx, q, v, r, p, name, original); result.Code != "ok" {
				return result
			}
		}
	}
	return ok
}
func (v vault) drop(d int, id string) bool {
	return v.bound(d, id) && unix.Unlinkat(v.fd, id, unix.AT_REMOVEDIR) == nil && unix.Fsync(v.fd) == nil && v.bound(-1, "")
}
func (v vault) trash(ctx context.Context, q Request, p int, name string, t archiveTree) Result {
	if len(v.records) >= 10000 {
		return Result{Code: "unsafe"}
	}
	r := Record{ID: rand.Text(), Relative: q.Relative, Created: v.timestamp(), Size: t.size, Digest: t.digest()}
	if r.Created == 0 {
		return Result{Code: "unsafe"}
	}
	d := privateDir(v.fd, r.ID, true)
	if d < 0 {
		return Result{Code: "failed"}
	}
	defer unix.Close(d)
	// 先落原路径，断电后也可本机辨认。改名会更新顶层 ctime。
	if !writeMark(d, r, unix.XATTR_CREATE) || unix.Fsync(v.fd) != nil || ctx.Err() != nil || !sameChild(p, name, t.items[len(t.items)-1].info) || !v.bound(d, r.ID) || !v.valid() || unix.Renameat2(p, name, d, "data", unix.RENAME_NOREPLACE) != nil {
		if !v.drop(d, r.ID) {
			return Result{Code: "unknown"}
		}
		return Result{Code: "failed"}
	}
	var after archiveTree
	if !after.scan(ctx, d, "data", "", q.FullPath(), 0) {
		return Result{Code: "unknown"}
	}
	t.items[len(t.items)-1].info.Changed = after.items[len(after.items)-1].info.Changed
	r.Digest = after.digest()
	if t.digest() != r.Digest || !v.bound(d, r.ID) || !writeMark(d, r, unix.XATTR_REPLACE) || unix.Fsync(p) != nil || !v.bound(d, r.ID) {
		return Result{Code: "unknown"}
	}
	return Result{Code: "ok"}
}
func sameChild(p int, name string, want stat) bool {
	fd, _, s, c := child(p, name)
	if fd >= 0 {
		unix.Close(fd)
	}
	return c == "ok" && s == want
}
func (v vault) openRecord(ctx context.Context, q Request, r Record) (int, archiveTree, bool) {
	d := privateDir(v.fd, r.ID, false)
	var t archiveTree
	if d < 0 {
		return -1, t, false
	}
	var found Record
	if !readMark(d, &found) || found != r || !t.scan(ctx, d, "data", "", q.Path+"/"+r.Relative, 0) || t.digest() != r.Digest || t.size != r.Size || r.History && t.items[len(t.items)-1].dir {
		unix.Close(d)
		return -1, t, false
	}
	return d, t, true
}
func (m *Manager) processRecord(ctx context.Context, q Request, v vault, r Record, p int, name string, original archiveTree) Result {
	unknown := Result{Code: "unknown"}
	verified := func(success bool) Result {
		if success {
			return Result{Code: "ok"}
		}
		return unknown
	}
	d, t, ok := v.openRecord(ctx, q, r)
	if !ok {
		return unknown
	}
	defer unix.Close(d)
	allowed := func() bool { return v.bound(d, r.ID) && v.valid() }
	if !allowed() {
		return unknown
	}
	if q.Action != "restore" {
		return verified(t.remove(ctx, d, "data", allowed) && v.drop(d, r.ID))
	}
	last := t.items[len(t.items)-1]
	if r.History {
		if last.dir {
			return unknown
		}
		fd, _, s, c := child(d, "data")
		if fd < 0 {
			return unknown
		}
		file := os.NewFile(uintptr(fd), "data")
		defer file.Close()
		if c != "ok" || s != last.info {
			return unknown
		}
		var st unix.Stat_t
		if unix.Fstatat(p, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameChild(p, name, original.items[0].info) {
			return unknown
		}
		q.Identity = childIdentity(q, q.Relative, st)
		return m.replace(ctx, q, file, r.Size, func() bool { return sameChild(d, "data", s) && allowed() })
	}
	again, _, c := m.walkWrite(ctx, q, parent(q.Relative), true)
	if c != "ok" {
		return unknown
	}
	defer unix.Close(again)
	if !sameDirectory(p, again) || !allowed() || !sameChild(d, "data", last.info) || unix.Renameat2(d, "data", again, name, unix.RENAME_NOREPLACE) != nil {
		return unknown
	}
	var restored archiveTree
	if !restored.scan(ctx, again, name, "", q.FullPath(), 0) {
		return unknown
	}
	last.info.Changed = restored.items[len(restored.items)-1].info.Changed
	t.items[len(t.items)-1] = last
	return verified(restored.digest() == t.digest() && unix.Fsync(again) == nil && v.drop(d, r.ID))
}
