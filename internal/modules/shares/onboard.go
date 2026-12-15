package shares

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

type Request struct {
	Version       string        `json:"version,omitempty"`
	Private       string        `json:"-"`
	Export        *ExportChange `json:"export,omitempty"`
	Share         *ShareChange  `json:"share,omitempty"`
	Action        string        `json:"action"`
	Confirmed     bool          `json:"confirmed"`
	Ticket        string        `json:"ticket"`
	ConfirmTarget string        `json:"confirmTarget"`
}

func (r Request) Valid() bool {
	if r.Version != "" || r.restore() || r.Action == "smbHistory" || r.Action == "nfsHistory" {
		return r.validHistory()
	}
	if r.Export != nil {
		return r.Share == nil && r.validExport()
	}
	if r.Share != nil {
		return r.validShare()
	}
	if !r.Confirmed {
		return r == (Request{Action: "preview"}) || r == (Request{Action: "list"})
	}
	_, err := hex.DecodeString(r.Ticket)
	return err == nil && len(r.Ticket) == 64 && (r.Action == "smb" && r.ConfirmTarget == SMB || r.Action == "nfs" && r.ConfirmTarget == NFS)
}

type Result struct {
	ShadowCheck *ShadowCheck  `json:"shadowCheck,omitempty"`
	ConfigState string        `json:"configState,omitempty"`
	Versions    []Version     `json:"versions,omitempty"`
	Before      string        `json:"before,omitempty"`
	After       string        `json:"after,omitempty"`
	Checks      []ExportCheck `json:"checks,omitempty"`
	Code        string        `json:"code"`
	Ticket      string        `json:"ticket,omitempty"`
	*View
}
type grant struct {
	owner    string
	expires  time.Time
	baseline [32]byte
}
type Manager struct {
	shadowProbe   func(context.Context, Share) (ShadowCheck, string)
	ExportProof   func(context.Context, string) (string, error)
	IdentityProof func([]string) (string, error)
	host
	mu     sync.Mutex
	grants map[string]grant
}

func (v snapshot) baseline() [32]byte { return sha256.Sum256([]byte(fmt.Sprintf("%#v", v))) }
func (s Status) ready() bool          { return s.State == "ready" && s.Service == "active" }

func (m *Manager) Apply(ctx context.Context, owner string, q Request) Result {
	if !m.mu.TryLock() {
		return Result{Code: "unavailable"}
	}
	defer m.mu.Unlock()
	if _, err := hex.DecodeString(owner); err != nil || len(owner) != 64 || !q.Valid() || ctx.Err() != nil {
		return Result{Code: "invalid"}
	}
	if q.Export != nil || q.Action == "nfsHistory" || q.Action == "nfsRestore" {
		return m.changeNFS(ctx, owner, q)
	}
	if q.Share != nil || q.Action == "smbHistory" || q.Action == "smbRestore" {
		return m.changeSMB(ctx, owner, q)
	}
	if !q.Confirmed {
		v := m.observe(ctx)
		if ctx.Err() != nil {
			return Result{Code: "unavailable"}
		}
		// 清单读取不能签发接管票据，否则反复搜索会耗尽确认配额。
		if q.Action == "list" {
			return Result{Code: "ok", View: &v.View}
		}
		r := Result{Code: "preview", View: &v.View}
		if v.SMB.ready() || v.NFS.ready() {
			return m.issue(owner, v.baseline(), r)
		}
		return r
	}
	g, ok := m.grants[q.Ticket]
	if !ok || owner != g.owner || !time.Now().Before(g.expires) {
		return Result{Code: "conflict"}
	}
	delete(m.grants, q.Ticket)
	v := m.observe(ctx)
	if v.baseline() != g.baseline || ctx.Err() != nil || !time.Now().Before(g.expires) {
		return Result{Code: "conflict"}
	}
	if q.Action == "smb" && v.SMB.ready() {
		return Result{Code: m.connectSMB(ctx, v)}
	}
	if q.Action == "nfs" && v.NFS.ready() {
		return Result{Code: m.connectNFS(ctx, v)}
	}
	return Result{Code: "conflict"}
}

func (h host) matches(path string, want file) bool {
	got, err := h.read(path)
	return err == nil && got == want
}
func (h host) remove(path string, want file) bool {
	return h.matches(path, want) && os.Remove(path) == nil
}
func (h host) create(path, data string, mode os.FileMode) (file, bool) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return file{}, false
	}
	defer f.Close()
	if _, err = f.WriteString(data); err != nil || f.Chown(-1, int(h.uid)) != nil || f.Chmod(mode) != nil || f.Sync() != nil {
		return file{}, false
	}
	info, err := f.Stat()
	if err != nil {
		return file{}, false
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, current) {
		return file{}, false
	}
	got, err := h.read(path)
	return got, err == nil && got.Data == data && got.Mode == mode
}
func (h host) ensure(dir, expected string) (string, bool) {
	if expected == "" && os.Mkdir(dir, 0755) != nil {
		return "", false
	}
	id, err := h.directory(dir)
	return id, err == nil && (expected == "" || expected == id)
}
func (h host) connectNFS(ctx context.Context, v snapshot) string {
	path := h.path(NFS)
	dir := filepath.Dir(path)
	parent, ok := h.ensure(dir, v.nfsParent)
	if !ok || ctx.Err() != nil {
		return "conflict"
	}
	// 空文件不改变授权，禁止重载尚未发布的外部导出。
	own, ok := h.create(path, marker, 0644)
	if !ok {
		return "unknown"
	}
	now := h.observe(ctx)
	if now.nfsParent == parent && now.others == v.others && now.NFS.State == "managed" && now.NFS.Service == "active" && now.export == own && now.exports == v.exports && ctx.Err() == nil {
		return "ok"
	}
	if now.nfsParent != parent || now.others != v.others || !h.remove(path, own) {
		return "unknown"
	}
	check := h.observe(ctx)
	if check.nfsParent == parent && check.others == v.others && check.NFS.ready() && check.exports == v.exports {
		return "restored"
	}
	return "unknown"
}
func withoutInclude(config string) string {
	lines := strings.Split(config, "\n")
	var out []string
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if t != "include =" && t != "include = "+smbFile {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}
func (h host) connectSMB(ctx context.Context, v snapshot) string {
	main, managed := h.path(SMB), h.path(smbFile)
	// 交换后原主配置留在同目录作为手动恢复依据。已有同名文件不接管。
	backup := main + ".qishu-original"

	dir := filepath.Dir(managed)
	parent, ok := h.ensure(dir, v.smbParent)
	if !ok || ctx.Err() != nil {
		return "conflict"
	}
	stable := func() bool { id, err := h.directory(dir); return err == nil && id == parent }
	candidate, ok := h.create(backup, v.main.Data+include, v.main.Mode)
	if !ok {
		return "unknown"
	}
	own, ok := h.create(managed, marker, 0644)
	if !ok {
		h.remove(backup, candidate)
		return "unknown"
	}
	abort := func(code string) string {
		if stable() && h.remove(managed, own) && h.remove(backup, candidate) {
			return code
		}
		return "unknown"
	}
	validated, err := h.run(ctx, "testparm", "-s", backup)
	if err != nil || !strings.Contains(validated, "include = "+smbFile) || withoutInclude(validated) != v.normalized {
		return abort("invalid")
	}
	if !stable() || !h.matches(main, v.main) || !h.matches(backup, candidate) || !h.matches(managed, own) || ctx.Err() != nil {
		return abort("conflict")
	}
	exchange := func() bool {
		return unix.Renameat2(unix.AT_FDCWD, backup, unix.AT_FDCWD, main, unix.RENAME_EXCHANGE) == nil
	}
	if !exchange() {
		return abort("failed")
	}
	unchanged := func() bool {
		return stable() && h.matches(main, candidate) && h.matches(backup, v.main) && h.matches(managed, own)
	}
	verify := func(ctx context.Context, expected string) bool {
		got, err := h.run(ctx, "testparm", "-s", main)
		if err != nil || got != expected {
			return false
		}
		if _, err = h.run(ctx, "smbcontrol", "smbd", "reload-config"); err != nil {
			return false
		}
		live, err := h.listing(ctx)
		return err == nil && live == v.live && ctx.Err() == nil
	}
	if !unchanged() {
		return "unknown"
	}
	if verify(ctx, validated) && unchanged() {
		return "ok"
	}
	// 外部改动或证据不足时保留现场，不能用旧版本掩盖并发变更。
	if !unchanged() || !exchange() || !h.matches(main, v.main) {
		return "unknown"
	}
	recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if abort("restored") == "restored" && verify(recovery, v.normalized) && h.matches(main, v.main) {
		return "restored"
	}
	return "unknown"
}

func (m *Manager) issue(owner string, baseline [32]byte, r Result) Result {
	if m.grants == nil {
		m.grants = make(map[string]grant)
	}
	for k, g := range m.grants {
		if !time.Now().Before(g.expires) {
			delete(m.grants, k)
		}
	}
	if len(m.grants) >= 256 {
		return Result{Code: "unavailable"}
	}
	var nonce [32]byte
	rand.Read(nonce[:])
	r.Ticket = hex.EncodeToString(nonce[:])
	m.grants[r.Ticket] = grant{owner, time.Now().Add(2 * time.Minute), baseline}
	return r
}
