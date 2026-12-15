// Package directories 核对和更改共享目录权限。
package directories

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"qishu/internal/modules/identities"
)

type Request struct {
	Draft               *string       `json:"draft,omitzero"`
	Version             string        `json:"version,omitempty"`
	Size                int64         `json:"size,omitempty"`
	Conflict            string        `json:"conflict,omitempty"`
	DestinationRoot     string        `json:"destinationRoot,omitempty"`
	DestinationRevision string        `json:"destinationRevision,omitempty"`
	DestinationProof    string        `json:"destinationProof,omitempty"`
	Record              string        `json:"record,omitempty"`
	Days                int           `json:"days,omitempty"`
	Versions            int           `json:"versions,omitempty"`
	Filter              *SearchFilter `json:"filter,omitzero"`
	Destination         string        `json:"destination,omitempty"`
	DefaultIDs          string        `json:"defaultIDs,omitempty"`
	Revision            string        `json:"revision,omitempty"`
	Relative            string        `json:"relative,omitempty"`
	Identity            string        `json:"identity,omitempty"`
	Offset              int           `json:"offset,omitempty"`
	Proof               string        `json:"proof,omitempty"`

	Discard    bool   `json:"discard,omitempty"`
	Scope      string `json:"scope,omitempty"`
	FileMode   string `json:"fileMode,omitempty"`
	FileRemove string `json:"fileRemove,omitempty"`
	Snapshot   bool   `json:"snapshot,omitempty"`
	Target     string `json:"target,omitempty"`
	Step       bool   `json:"step,omitempty"`
	Path       string `json:"path"`
	Action     string `json:"action"`
	User       string `json:"user,omitempty"`
	Group      string `json:"group,omitempty"`
	Mode       string `json:"mode,omitempty"`
	Remove     string `json:"remove,omitempty"`
	Ticket     string `json:"ticket,omitempty"`
	Confirmed  bool   `json:"confirmed,omitempty"`
}
type Frame struct {
	Owner string  `json:"owner"`
	Admin bool    `json:"admin"`
	Query Request `json:"query"`
}
type Permissions struct {
	UID  int    `json:"uid"`
	GID  int    `json:"gid"`
	Mode string `json:"mode"`
}
type Result struct {
	Text        *string  `json:"text,omitzero"`
	Version     string   `json:"version,omitempty"`
	Destination string   `json:"destination,omitempty"`
	Archive     *Archive `json:"archive,omitempty"`
	Identity    string   `json:"identity,omitempty"`
	Proof       string   `json:"proof,omitempty"`
	Roots       []Root   `json:"roots,omitempty"`
	Entries     []Entry  `json:"entries,omitempty"`
	More        bool     `json:"more,omitempty"`

	Summary   *Summary     `json:"summary,omitempty"`
	Operation string       `json:"operation,omitempty"`
	Code      string       `json:"code"`
	Ticket    string       `json:"ticket,omitempty"`
	Current   *Permissions `json:"current,omitempty"`
	Next      *Permissions `json:"next,omitempty"`
	Source    string       `json:"source,omitempty"`
}

var mode = regexp.MustCompile("^[02]?[0-7]{3}$")
var key = regexp.MustCompile("^[a-f0-9]{64}$")
var path = regexp.MustCompile(`^(/[^./[:cntrl:]][^/[:cntrl:]]*)+$`)

func dataPath(p string) bool {
	if len(p) > 4095 || !path.MatchString(p) || filepath.Clean(p) != p {
		return false
	}
	root, _, _ := strings.Cut(p[1:], "/")
	switch root {
	case "bin", "boot", "cdrom", "dev", "efi", "etc", "home", "lib", "lib32", "lib64", "libx32", "lost+found", "opt", "proc", "root", "run", "sbin", "snap", "sys", "tmp", "usr", "var", "vmlinuz", "initrd.img", "swapfile", "sysroot", "bootloader", "initrd", "live", "nix":
		return false
	}
	return !strings.Contains(p+"/", "/lost+found/")
}

func (q Request) Valid() bool {
	if !q.Editor() && (q.Draft != nil || q.Version != "") {
		return false
	}
	if q.Action != "upload" && q.Action != "download" && (q.Size != 0 || q.Conflict != "") {
		return false
	}
	if !q.Transfer() && (q.DestinationRoot != "" || q.DestinationRevision != "" || q.DestinationProof != "") {
		return false
	}
	if q.Filter != nil && q.Action != "search" {
		return false
	}
	if q.Action == "roots" {
		return q == (Request{Action: "roots"})
	}
	if q.Discard && !q.Step {
		return false
	}
	if !dataPath(q.Path) || q.Path == "/mnt" || q.Path == "/srv" || q.Path == "/media" || len(q.User) > 31 || len(q.Group) > 31 {
		return false
	}
	if q.FileWrite() {
		return q.validWrite()
	}
	if q.Record != "" || q.Days != 0 || q.Versions != 0 || q.Destination != "" || q.DefaultIDs != "" {
		return false
	}
	if q.Action == "grant" || q.Action == "browse" || q.Action == "search" || q.Action == "revoke" {
		return q.validFiles()
	}
	if q.Revision != "" || q.Relative != "" || q.Identity != "" || q.Offset != 0 || q.Proof != "" {
		return false
	}
	if q.Action == "inspect" {
		return q == (Request{Action: "inspect", Path: q.Path})
	}
	if q.Confirmed != (q.Ticket != "") || q.Confirmed && len(q.Ticket) != 26 || !mode.MatchString(q.Mode) {
		return false
	}
	if q.Scope != "" {
		if q.Action != "replace" && q.Action != "adjust" || q.Scope != "all" && q.Scope != "directories" && q.Scope != "files" {
			return false
		}
		if q.Confirmed && q.Target != q.Path || !q.Confirmed && (q.Target != "" || q.Step) {
			return false
		}
		if q.Scope == "directories" {
			if q.FileMode != "" || q.FileRemove != "" {
				return false
			}
		} else if !mode.MatchString(q.FileMode) || bits(q.FileMode) > 0777 || q.Action == "adjust" && (!mode.MatchString(q.FileRemove) || bits(q.FileRemove) > 0777 || bits(q.FileMode)&bits(q.FileRemove) != 0) || q.Action == "replace" && q.FileRemove != "" {
			return false
		}
	} else if q.FileMode != "" || q.FileRemove != "" || q.Snapshot || q.Target != "" || q.Step {
		return false
	}
	switch q.Action {
	case "create":
		return filepath.Dir(q.Path) != "/" && q.Remove == "" && q.User != "" && q.Group != ""
	case "replace":
		return q.Remove == ""
	case "adjust":
		return mode.MatchString(q.Remove) && bits(q.Mode)&bits(q.Remove) == 0
	}
	return false
}
func (f Frame) Valid() bool {
	q := f.Query
	return (!q.Transfer() || q.DestinationProof != "") && f.Admin && key.MatchString(f.Owner) && q.Valid() && q.Action != "roots" && q.Action != "revoke" && (q.Action != "browse" && q.Action != "search" && !q.FileWrite() || q.Proof != "")
}
func bits(v string) uint32 { n, _ := strconv.ParseUint(v, 8, 32); return uint32(n) }
func octal(v uint32) string {
	s := strconv.FormatUint(uint64(v), 8)
	return strings.Repeat("0", 4-len(s)) + s
}

type baseline struct {
	Digest [32]byte
	Frame  Frame
	Node   node
	Next   Permissions
}
type grant struct {
	base    baseline
	expires time.Time
}
type Manager struct {
	editorKey     string
	unlinkSource  func(int, string, int) error
	renameVersion func(int, string, int, string, uint) error
	copyVersion   func(io.Writer, io.Reader) (int64, error)
	active        *plan
	scanChild     func(int, string) (int, bool, stat, string)
	snapshot      func(context.Context, string) bool
	change        func(int, uint32) error
	// 调用方持有 Helper 设备槽，挂载操作和目录操作互斥。
	grants  map[string]grant
	open    func(context.Context, Request) (int, node, string)
	resolve func(string, string) (int, int, bool)
}

func Native() *Manager {
	return &Manager{editorKey: rand.Text(), unlinkSource: unix.Unlinkat, renameVersion: unix.Renameat2, copyVersion: io.Copy, scanChild: child, snapshot: createSnapshot, change: unix.Fchmod, grants: map[string]grant{}, open: openTarget, resolve: identities.OrdinaryIDs}
}
func (m *Manager) Apply(ctx context.Context, f Frame) Result {
	if !f.Valid() || ctx.Err() != nil {
		return Result{Code: "invalid"}
	}
	if m.active != nil && !time.Now().Before(m.active.until) {
		m.active = nil
	}
	q := f.Query
	if q.Action == "search" {
		return m.search(ctx, q)
	}
	if q.Action == "browse" {
		return m.browse(ctx, q)
	}
	if q.Action == "roots" || q.Action == "revoke" {
		return Result{Code: "invalid"}
	}
	if q.Step {
		return m.step(ctx, f)
	}
	g := m.grants[q.Ticket]
	delete(m.grants, q.Ticket)
	f.Query.Draft = nil
	f.Query.Target = ""
	f.Query.Ticket = ""
	f.Query.Confirmed = false
	if q.Confirmed && (g.base.Frame != f || !time.Now().Before(g.expires)) {
		return Result{Code: "stale"}
	}
	if q.Editor() {
		return m.edit(ctx, f, q, g)
	}
	if q.Action == "upload" || q.Action == "download" {
		if q.Confirmed || q.Action == "download" {
			return Result{Code: "invalid"}
		}
		return m.upload(ctx, f, nil, grant{})
	}
	if q.Transfer() {
		return m.transfer(ctx, f, q, g)
	}
	if q.archiveAction() {
		return m.archive(ctx, f, q, g)
	}
	if q.FileWrite() && q.Action != "permissions" {
		return m.arrange(ctx, f, q, g)
	}
	fd, n, code := m.checked(ctx, q, false)
	if fd < 0 {
		return Result{Code: code}
	}
	defer unix.Close(fd)
	r := Result{Code: code, Source: n.Source}
	if q.Action != "create" {
		r.Current = &n.Permissions
	}
	if q.Action == "grant" {
		proof := rootProof(fd, n)
		if proof == "" {
			return Result{Code: "unsafe"}
		}
		r.Proof = proof
		code = "ok"
	}
	if code != "ok" || q.Action == "inspect" {
		return r
	}
	uid, gid, ok := m.resolve(q.User, q.Group)
	if !ok {
		return Result{Code: "identity"}
	}
	if uid < 0 {
		uid = n.UID
	}
	if gid < 0 {
		gid = n.GID
	}
	v := bits(q.Mode)
	if q.Action == "adjust" {
		v = (bits(n.Mode) | v) &^ bits(q.Remove)
	}
	// 不提供 sticky 或 setuid 编辑，覆盖时也保留。
	if q.Action != "create" && q.Action != "grant" {
		v |= bits(n.Mode) & 05000
	}
	next := Permissions{uid, gid, octal(v)}
	r.Next = &next
	base := baseline{Frame: f, Node: n, Next: next}
	if q.Action == "grant" {
		base.Digest = sha256.Sum256([]byte(r.Proof))
	}
	var work *plan
	if q.Scope != "" {
		if q.Snapshot && !dataset.MatchString(n.Source) {
			return Result{Code: "invalid"}
		}
		work = &plan{scanChild: m.scanChild, frame: f, root: n, uid: uid, gid: gid}
		if !work.scan(ctx, fd) {
			return Result{Code: "unsafe"}
		}
		base.Digest = work.digest
		r.Summary = &work.report
		if q.Scope != "all" {
			r.Next = nil
		}
	}
	if !q.Confirmed {
		return m.issue(f, base, r)
	}
	if base != g.base || !time.Now().Before(g.expires) || ctx.Err() != nil {
		return Result{Code: "stale"}
	}
	// 挂载和身份查询可能耗时，写入前再次从路径打开并核对，后续只操作描述符。
	current, checked, c := m.checked(ctx, q, false)
	if current < 0 {
		return Result{Code: "stale"}
	}
	defer unix.Close(current)
	if q.Action == "grant" {
		if checked != n || rootProof(current, checked) != r.Proof || ctx.Err() != nil || !time.Now().Before(g.expires) {
			return Result{Code: "stale"}
		}
		r.Code = "ok"
		return r
	}
	if c != "ok" || checked != n || ctx.Err() != nil || !time.Now().Before(g.expires) {
		return Result{Code: "stale"}
	}
	if work != nil {
		if m.active != nil && time.Now().Before(m.active.until) {
			return Result{Code: "unavailable"}
		}
		if q.Snapshot && len(work.items) > 0 {
			name := n.Source + "@qishu-permissions-" + rand.Text()
			work.report.Snapshot = name
			created := m.snapshot(ctx, name)
			post, identity, verified := m.open(ctx, q)
			if post >= 0 {
				unix.Close(post)
			}
			if !created || post < 0 || verified != "ok" || identity != n || ctx.Err() != nil {
				work.report.Stop = "snapshot"
				return Result{Code: "unknown", Summary: &work.report}
			}
		}
		return m.continuePlan(work)
	}
	return m.commit(ctx, q, current, n, next)
}
func (m *Manager) commit(ctx context.Context, q Request, fd int, n node, next Permissions) Result {
	if cur, c := metadata(fd); c != "ok" || cur != n.stat {
		return Result{Code: "stale"}
	}
	created := q.Action == "create"
	if created {
		name := filepath.Base(q.Path)
		if unix.Mkdirat(fd, name, 0700) != nil {
			return Result{Code: "failed"}
		}
		child, e := unix.Openat(fd, name, flags, 0)
		if e != nil {
			return Result{Code: "unknown"}
		}
		defer unix.Close(child)
		fd = child
		s, c := metadata(fd)
		if c != "ok" || s.Mount != n.Mount || s.UID != unix.Geteuid() || bits(s.Mode)&0777 != 0700 {
			return Result{Code: "unknown"}
		}
		n.stat = s
	}
	if n.UID != next.UID || n.GID != next.GID {
		if unix.Fchown(fd, next.UID, next.GID) != nil {
			if created {
				return Result{Code: "partial"}
			}
			return Result{Code: "failed"}
		}
	}
	if cur, c := metadata(fd); c != "ok" || cur.UID != next.UID || cur.GID != next.GID || bits(cur.Mode)&0777 != bits(n.Mode)&0777 {
		return Result{Code: "unknown"}
	}
	err := m.change(fd, bits(next.Mode))
	if !q.FileWrite() {
		q.Action = "inspect"
	}
	check, after, c := m.checked(ctx, q, true)
	if check < 0 {
		return Result{Code: "unknown"}
	}
	defer unix.Close(check)
	if c != "ok" || after.Inode != n.Inode || after.Mount != n.Mount || after.Source != n.Source || after.Evidence != n.Evidence {
		return Result{Code: "unknown"}
	}
	if cur, code := metadata(fd); q.FileWrite() && (code != "ok" || cur != after.stat) {
		return Result{Code: "unknown"}
	}
	r := Result{Code: "ok", Current: &after.Permissions, Source: after.Source}
	if err != nil || after.Permissions != next {
		r.Code = "partial"
		if !created && after.Permissions == n.Permissions {
			r.Code = "failed"
		}
	}
	return r
}

func (m *Manager) issue(f Frame, base baseline, r Result) Result {
	for k, p := range m.grants {
		if p.base.Frame.Owner == f.Owner || !time.Now().Before(p.expires) {
			delete(m.grants, k)
		}
	}
	if len(m.grants) >= 128 {
		return Result{Code: "unavailable"}
	}
	r.Proof = ""
	r.Code = "preview"
	r.Ticket = rand.Text()
	m.grants[r.Ticket] = grant{base, time.Now().Add(2 * time.Minute)}
	return r
}
