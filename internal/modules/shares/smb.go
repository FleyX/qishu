package shares

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/sys/unix"
)

type Share struct {
	Name          string `json:"name"`
	Path          string `json:"path"`
	Comment       string `json:"comment"`
	Browseable    bool   `json:"browseable"`
	ReadOnly      bool   `json:"readOnly"`
	CreateMask    string `json:"createMask"`
	DirectoryMask string `json:"directoryMask"`
	Inherit       bool   `json:"inherit"`
	Readers       string `json:"readers"`
	Writers       string `json:"writers"`
	Shadow        string `json:"shadow,omitempty"`
}
type ShareChange struct {
	Revision string `json:"revision"`
	Value    Share  `json:"value"`
}

var shareName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$")
var principal = regexp.MustCompile("^[+]?[a-z_][a-z0-9_-]{0,30}$")
var mask = regexp.MustCompile("^0[0-7]{3}$")
var digest = regexp.MustCompile("^[a-f0-9]{64}$")

func (s Share) subjects() []string { return strings.Fields(s.Readers + " " + s.Writers) }
func (s Share) valid() bool {
	if !shadowName.MatchString(s.Shadow) || !shareName.MatchString(s.Name) || slices.Contains([]string{"homes", "global", "printers", "ipc", "admin"}, strings.ToLower(s.Name)) || !mask.MatchString(s.CreateMask) || !mask.MatchString(s.DirectoryMask) || len(s.Path) > 512 || len(s.Comment) > 160 || !filepath.IsAbs(s.Path) || filepath.Clean(s.Path) != s.Path {
		return false
	}
	for _, v := range []string{s.Path, s.Comment} {
		if strings.TrimSpace(v) != v || strings.ContainsAny(v, "%\\\"#;|") || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return false
		}
	}
	names := s.subjects()
	if len(names) == 0 || len(names) > 32 || s.ReadOnly && s.Writers != "" || !s.ReadOnly && s.Writers == "" {
		return false
	}
	for _, v := range []string{s.Readers, s.Writers} {
		if strings.Join(strings.Fields(v), " ") != v {
			return false
		}
	}
	for i, n := range names {
		if !principal.MatchString(n) || slices.Contains(names[:i], n) {
			return false
		}
	}
	return true
}
func (q Request) validShare() bool {
	return slices.Contains([]string{"shareCreate", "shareUpdate", "shareDelete"}, q.Action) && digest.MatchString(q.Share.Revision) && q.Share.Value.valid() &&
		(!q.Confirmed && q.Ticket == "" && q.ConfirmTarget == "" || q.Confirmed && q.ConfirmTarget == q.Share.Value.Name && digest.MatchString(q.Ticket))
}
func yes(v bool) string {
	if v {
		return "Yes"
	}
	return "No"
}

// 默认只读，只有 write list 可以写。+ 明确限定 Unix 组，避免同名网络组歧义。
func (s Share) options() [][2]string {
	opts := [][2]string{
		{"path", s.Path},
		{"comment", s.Comment},
		{"browseable", yes(s.Browseable)},
		{"read only", "Yes"},
		{"guest ok", "No"},
		{"guest only", "No"},
		{"valid users", strings.Join(s.subjects(), " ")},
		{"write list", s.Writers},
		{"create mask", s.CreateMask},
		{"directory mask", s.DirectoryMask},
		{"inherit permissions", yes(s.Inherit)},
		{"admin users", ""},
		{"invalid users", ""},
		{"force user", ""},
		{"force group", ""},
		{"read list", ""},
		{"force create mode", "0000"},
		{"force directory mode", "0000"},
		{"follow symlinks", "No"},
	}
	return append(opts, s.shadowOptions()...)
}
func render(list []Share) string {
	var b strings.Builder
	b.WriteString(marker)
	for _, s := range list {
		data, _ := json.Marshal(s)
		fmt.Fprintf(&b, "# share %s\n[%s]\n", data, s.Name)
		for _, kv := range s.options() {
			fmt.Fprintf(&b, "%s = %s\n", kv[0], kv[1])
		}
	}
	return b.String()
}
func (v *snapshot) loadShares() bool {
	var list []Share
	for line := range strings.Lines(v.managed.Data) {
		if !strings.HasPrefix(line, "# share ") {
			continue
		}
		var s Share
		if len(list) >= 32 || json.Unmarshal([]byte(strings.TrimPrefix(line, "# share ")), &s) != nil || !s.valid() || s.Shadow == "detect" || v.taken(s.Name, list) {
			return false
		}
		list = append(list, s)
	}
	if render(list) != v.managed.Data {
		return false
	}
	for _, s := range list {
		for _, name := range s.subjects() {
			refs := &v.Refs.Users
			if strings.HasPrefix(name, "+") {
				refs = &v.Refs.Groups
				name = name[1:]
			}
			if !slices.Contains(*refs, name) {
				*refs = append(*refs, name)
			}
		}
	}
	v.Shares = list
	v.ShareRevision = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%#v%#v%s", v.main, v.managed, v.smbParent))))
	return true
}
func (v snapshot) taken(name string, list []Share) bool {
	return slices.ContainsFunc(v.SMB.Entries, func(n string) bool { return strings.EqualFold(name, n) }) || slices.ContainsFunc(list, func(s Share) bool { return strings.EqualFold(name, s.Name) })
}
func (v snapshot) plan(q Request) ([]Share, bool) {
	s := q.Share.Value
	list := slices.Clone(v.Shares)
	i := slices.IndexFunc(list, func(old Share) bool { return s.Name == old.Name })
	if q.Action == "shareCreate" {
		return append(list, s), len(list) < 32 && !v.taken(s.Name, list)
	}
	if i < 0 {
		return nil, false
	}
	if q.Action == "shareDelete" {
		ok := list[i] == s
		return slices.Delete(list, i, i+1), ok
	}
	list[i] = s
	return list, true
}

// testparm -sv 仅输出各共享相对全局默认值的差异。
func effectiveSMB(data string, list []Share) bool {
	sections := map[string]map[string]string{}
	var section map[string]string
	for line := range strings.Lines(data) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			name := strings.ToLower(line[1 : len(line)-1])
			if sections[name] != nil {
				return false
			}
			section = map[string]string{}
			sections[name] = section
		} else if k, val, ok := strings.Cut(line, "="); ok && section != nil {
			section[strings.TrimSpace(k)] = strings.TrimSpace(val)
		}
	}
	// 本地账户授权不允许通过主配置重映射身份，也不接管外部 VFS 和执行钩子。
	for _, key := range []string{"username map", "username map script", "default service", "afs username map"} {
		if sections["global"][key] != "" {
			return false
		}
	}
	for _, s := range list {
		sec := sections[strings.ToLower(s.Name)]
		if sec == nil {
			return false
		}
		checks := s.options()
		if s.Shadow == "" {
			checks = append(checks, [2]string{"vfs objects", ""})
		} else {
			if sections["global"]["vfs objects"] != "" {
				return false
			}
			for _, section := range []map[string]string{sections["global"], sec} {
				for k := range section {
					if strings.HasPrefix(strings.ToLower(k), "shadow:") && (!slices.Contains(checks, [2]string{k, section[k]}) || sections["global"][k] != "") {
						return false
					}
				}
			}
		}
		checks = append(checks, [2]string{"root preexec", ""}, [2]string{"root postexec", ""}, [2]string{"preexec", ""}, [2]string{"postexec", ""}, [2]string{"inherit owner", "no"}, [2]string{"inherit acls", "No"}, [2]string{"wide links", "No"}, [2]string{"printable", "No"}, [2]string{"available", "Yes"})
		for _, kv := range checks {
			got, ok := sec[kv[0]]
			if !ok {
				got, ok = sections["global"][kv[0]]
			}
			if !ok || got != kv[1] {
				return false
			}
		}
	}
	return sections["global"] != nil
}
func (m *Manager) proof(ctx context.Context, list []Share) (string, bool) {
	if m.ExportProof == nil || m.IdentityProof == nil {
		return "", false
	}
	var subjects []string
	var proof strings.Builder
	for _, s := range list {
		evidence, err := m.ExportProof(ctx, s.Path)
		if err != nil {
			return "", false
		}
		fmt.Fprintf(&proof, "%q", evidence)
		subjects = append(subjects, s.subjects()...)
	}
	ids, err := m.IdentityProof(subjects)
	return proof.String() + ids, err == nil
}
func (m *Manager) changeSMB(ctx context.Context, owner string, q Request) Result {
	conflict := Result{Code: "conflict"}
	g, ok := m.grants[q.Ticket]
	if q.Confirmed {
		if !ok || g.owner != owner || !time.Now().Before(g.expires) {
			return conflict
		}
		delete(m.grants, q.Ticket)
	}
	v := m.observe(ctx)
	if v.SMB.State != "managed" || v.SMB.Service != "active" || v.ShareRevision != q.Share.Revision || v.managed.Mode != 0644 || v.managed.Gid != m.uid {
		return conflict
	}
	next, ok := v.plan(q)
	if !ok {
		return conflict
	}
	all := slices.Concat(v.Shares, next)
	proof, ok := m.proof(ctx, all)
	if !ok || ctx.Err() != nil {
		return conflict
	}
	var check *ShadowCheck
	var shadowProof string
	target := q.Share.Value
	if target.Shadow != "" && q.Action != "shareDelete" {
		if m.shadowProbe == nil {
			return conflict
		}
		report, evidence := m.shadowProbe(ctx, target)
		if report.State != "ready" || ctx.Err() != nil {
			if q.Confirmed {
				return conflict
			}
			return Result{Code: "invalid", ShadowCheck: &report}
		}
		check = &report
		shadowProof = evidence
		for i := range next {
			if next[i].Name == target.Name {
				next[i].Shadow = report.Format
			}
		}
	}
	baseline := sha256.Sum256([]byte(fmt.Sprintf("%x%q%#v%q", v.baseline(), q.Action, *q.Share, proof+"|"+shadowProof)))
	if !q.Confirmed {
		return m.issue(owner, baseline, Result{Code: "preview", View: &v.View, ShadowCheck: check})
	}
	if baseline != g.baseline || !time.Now().Before(g.expires) {
		return conflict
	}
	stable := func(ctx context.Context) bool {
		got, ok := m.proof(ctx, all)
		if !ok || got != proof {
			return false
		}
		if check == nil {
			return true
		}
		report, evidence := m.shadowProbe(ctx, target)
		return report == *check && evidence == shadowProof
	}
	return Result{Code: m.publishSMB(ctx, v, next, stable)}
}
func (h host) publishSMB(ctx context.Context, v snapshot, next []Share, proof func(context.Context) bool) string {
	main, path := h.path(SMB), h.path(smbFile)
	dir := filepath.Dir(path)
	backup, check := path+".previous", path+".check"
	if n, e := unix.Llistxattr(path, nil); n != 0 || e != nil && e != unix.ENOTSUP {
		return "conflict"
	}
	candidate, ok := h.create(backup, render(next), 0644)
	if !ok {
		return "conflict"
	}
	config, ok := h.create(check, strings.TrimSuffix(v.main.Data, include)+"\n[global]\ninclude = "+backup+"\n", 0600)
	if !ok {
		h.remove(backup, candidate)
		return "conflict"
	}
	validated, err := h.run(ctx, "testparm", "-sv", check)
	if !h.remove(check, config) {
		return "unknown"
	}
	abort := func(code string) string {
		if h.remove(backup, candidate) {
			return code
		}
		return "unknown"
	}
	if err != nil || !effectiveSMB(validated, next) {
		return abort("invalid")
	}
	stable := func(active, saved file) bool {
		parent, e := h.directory(dir)
		return e == nil && parent == v.smbParent && h.matches(main, v.main) && h.matches(path, active) && h.matches(backup, saved)
	}
	exchange := func() bool {
		return unix.Renameat2(unix.AT_FDCWD, backup, unix.AT_FDCWD, path, unix.RENAME_EXCHANGE) == nil
	}
	if !proof(ctx) || !stable(v.managed, candidate) || ctx.Err() != nil {
		return abort("conflict")
	}
	if !exchange() {
		return abort("failed")
	}
	verify := func(ctx context.Context, list, previous []Share) bool {
		if _, err := h.run(ctx, "smbcontrol", "smbd", "reload-config"); err != nil {
			return false
		}
		got, e := h.run(ctx, "testparm", "-sv", main)
		if e != nil || !effectiveSMB(got, list) {
			return false
		}
		live, e := h.listing(ctx)
		if e != nil {
			return false
		}
		for _, s := range list {
			if strings.Contains("\n"+live, "\nDisk|"+s.Name+"|") != s.Browseable {
				return false
			}
			if status, e := h.run(ctx, "smbclient", "//127.0.0.1/"+s.Name, "-N", "-s", "/dev/null", "-c", "ls"); e != nil || status != "denied" {
				return false
			}
		}
		for line := range strings.Lines(v.live) {
			_, name, _ := strings.Cut(line, "|")
			name, _, _ = strings.Cut(name, "|")
			if !v.taken(name, v.Shares) || slices.Contains(v.SMB.Entries, name) {
				if !strings.Contains(live, strings.TrimSpace(line)) {
					return false
				}
			}
		}
		for _, s := range previous {
			if v.taken(s.Name, list) {
				continue
			}
			status, err := h.run(ctx, "smbclient", "//127.0.0.1/"+s.Name, "-N", "-s", "/dev/null", "-c", "ls")
			if err != nil || status != "absent" || strings.Contains("\n"+live, "\nDisk|"+s.Name+"|") {
				return false
			}
		}
		return ctx.Err() == nil
	}
	if !stable(candidate, v.managed) {
		return "unknown"
	}
	if verify(ctx, next, v.Shares) && proof(ctx) && stable(candidate, v.managed) && h.remove(backup, v.managed) {
		return "ok"
	}
	recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if !proof(recovery) || !stable(candidate, v.managed) || !exchange() || !stable(v.managed, candidate) {
		return "unknown"
	}
	if verify(recovery, v.Shares, next) && stable(v.managed, candidate) && h.remove(backup, candidate) {
		return "restored"
	}
	return "unknown"
}
