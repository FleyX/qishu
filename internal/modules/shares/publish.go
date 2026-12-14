package shares

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"golang.org/x/sys/unix"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
)

type ExportCheck struct {
	Path    string `json:"path,omitempty"`
	Address string `json:"address"`
	State   string `json:"state"`
}
type exportPlan struct {
	history       archive
	list          []Export
	current       snapshot
	next          string
	before, after exportRules
	paths         []string
	proof         string
}

func (m *Manager) exportState(ctx context.Context) snapshot {
	v := snapshot{}
	if _, err := m.safe(m.path("/etc"), true); err != nil {
		return v
	}
	m.dependencies(&v.NFS, "/usr/sbin/exportfs", "/usr/sbin/rpc.nfsd")
	v.NFS.State = m.nfs(ctx, &v)
	return v
}
func (m *Manager) pathProof(ctx context.Context, paths []string) string {
	if m.ExportProof == nil {
		return ""
	}
	sum := sha256.New()
	for _, p := range paths {
		v, e := m.ExportProof(ctx, p)
		if e != nil || v == "" || ctx.Err() != nil {
			return ""
		}
		fmt.Fprintf(sum, "%q%q", p, v)
	}
	return hex.EncodeToString(sum.Sum(nil))
}
func (m *Manager) planExport(ctx context.Context, q Request) (exportPlan, bool) {
	x := q.Export
	// 确认框展示同路径 SMB 授权，复核时需一并绑定这次读取的两份配置。
	v := m.observe(ctx)
	plan := exportPlan{current: v}
	if _, err := os.Lstat(m.path(NFS + ".previous")); !os.IsNotExist(err) {
		return plan, false
	}
	if v.ExportRevision == "" || v.export.Gid != m.uid || v.export.Mode != 0644 {
		return plan, false
	}
	a, ok := m.history(m.path(NFS))
	if !ok {
		return plan, false
	}
	plan.history = a
	if q.Action == "nfsHistory" {
		return plan, true
	}
	var list []Export
	if q.restore() {
		list, ok = parseManaged(a.selected(q.Version).Data)
		if !ok {
			return plan, false
		}
		for _, e := range list {
			if !q.permitted(e.Path) {
				return plan, false
			}
		}
	} else {
		if v.ExportRevision != x.Version {
			return plan, false
		}
		list = slices.Clone(v.Exports)
		index := slices.IndexFunc(list, func(item Export) bool { return item.Path == x.Path })
		if (index < 0) != (q.Action == "exportCreate") {
			return plan, false
		}
		switch q.Action {
		case "exportCreate":
			list = append(list, x.Export)
		case "exportUpdate":
			list[index] = x.Export
		case "exportDelete":
			list = slices.Delete(list, index, index+1)
		}
	}
	plan.list = list
	plan.next = renderExports(list)
	if q.restore() && plan.next == v.export.Data {
		return plan, true
	}
	var candidate snapshot
	if plan.next == v.export.Data || !candidate.parseNFS(v.external+plan.next) || len(list) > 64 {
		return plan, false
	}
	// exportfs -ra 同时应用所有文件，不能顺带发布外部待生效的修改。
	live, ok := effective(v.exports, true)
	if !ok {
		return plan, false
	}
	plan.before, ok = effective(v.external+v.export.Data, false)
	if !ok || !maps.Equal(plan.before, live) || !live.disjoint() {
		return plan, false
	}
	plan.after, ok = effective(v.external+plan.next, false)
	if !ok || !plan.after.disjoint() {
		return plan, false
	}
	paths := map[string]bool{}
	for _, e := range list {
		paths[e.Path] = true
	}
	for _, e := range v.Exports {
		paths[e.Path] = true
	}
	for _, p := range v.NFS.Entries {
		if paths[p] {
			return plan, false
		}
	}
	for _, p := range v.NFS.Entries {
		paths[p] = true
	}
	plan.paths = slices.Sorted(maps.Keys(paths))
	plan.proof = m.pathProof(ctx, plan.paths)
	return plan, plan.proof != ""
}
func (m *Manager) changeNFS(ctx context.Context, owner string, q Request) Result {
	conflict := Result{Code: "conflict"}
	g := m.grants[q.Ticket]
	if q.Confirmed {
		if g.owner != owner || !time.Now().Before(g.expires) {
			return conflict
		}
		delete(m.grants, q.Ticket)
	}
	plan, ok := m.planExport(ctx, q)
	if !ok || ctx.Err() != nil {
		return conflict
	}
	if q.Action == "nfsHistory" {
		return plan.history.list()
	}
	response := Result{Code: "preview", View: &plan.current.View}
	path := ""
	if q.restore() {
		response = difference(exportBlocks(plan.current.Exports), exportBlocks(plan.list))
		if response.Before == "" && response.After == "" {
			if q.Confirmed {
				return conflict
			}
			return response
		}
	} else {
		path = q.Export.Path
	}
	base := sha256.Sum256([]byte(fmt.Sprintf("nfs %q %q %q %q %x %q %q %x", q.Action, path, q.Version, q.Private, plan.current.baseline(), plan.next, plan.proof, plan.history.revision())))
	if !q.Confirmed {
		return m.issue(owner, base, response)
	}
	if g.baseline != base || !time.Now().Before(g.expires) {
		return conflict
	}
	return m.publish(ctx, plan, path, g.expires)
}

// 仅允许观察到原授权或本次候选的组合。第三方改动和缺失的外部规则都阻断自动恢复。
func (p exportPlan) attributable(live exportRules) bool {
	for k, v := range live {
		if p.before[k] != v && p.after[k] != v {
			return false
		}
	}
	for k, v := range p.before {
		if p.after[k] == v && live[k] != v {
			return false
		}
	}
	return true
}
func (p exportPlan) report(code, path string, live exportRules) Result {
	r := Result{Code: code}
	addresses := map[exportKey]bool{}
	for _, rules := range []exportRules{p.before, p.after} {
		for k := range rules {
			if k.Path == path || path == "" && p.before[k] != p.after[k] {
				addresses[k] = true
			}
		}
	}
	keys := slices.SortedFunc(maps.Keys(addresses), func(a, b exportKey) int {
		if a.Path != b.Path {
			return strings.Compare(a.Path, b.Path)
		}
		return strings.Compare(a.Address, b.Address)
	})
	for _, k := range keys {
		state := "unknown"
		if live != nil {
			switch live[k] {
			case p.after[k]:
				state = "applied"
			case p.before[k]:
				state = "previous"
			}
		}
		r.Checks = append(r.Checks, ExportCheck{k.Path, k.Address, state})
	}
	return r
}
func (m *Manager) publish(ctx context.Context, p exportPlan, path string, expires time.Time) Result {
	filePath := m.path(NFS)
	// 固定的非 .exports 备份兼作中断标记，已有现场不能覆盖。
	backup := filePath + ".previous"
	old := p.current.export
	if _, err := os.Lstat(backup); !os.IsNotExist(err) {
		return Result{Code: "conflict"}
	}
	next, ok := m.create(backup, p.next, old.Mode)
	if !ok {
		return Result{Code: "failed"}
	}
	exchange := func() bool {
		return unix.Renameat2(unix.AT_FDCWD, backup, unix.AT_FDCWD, filePath, unix.RENAME_EXCHANGE) == nil
	}
	read := func(ctx context.Context, want, other file) (exportRules, bool) {
		v := m.exportState(ctx)
		if !m.unchanged(filePath, p.history) || v.NFS.Service != "active" || m.pathProof(ctx, p.paths) != p.proof || ctx.Err() != nil {
			return nil, false
		}
		live, ok := effective(v.exports, true)
		if v.nfsParent != p.current.nfsParent || v.others != p.current.others || v.export != want || !m.matches(backup, other) || !m.matches(filePath, want) || ctx.Err() != nil {
			return live, false
		}
		return live, ok && p.attributable(live)
	}
	live, ok := read(ctx, old, next)
	if !ok || !maps.Equal(live, p.before) || !time.Now().Before(expires) || !exchange() {
		m.remove(backup, next)
		return Result{Code: "conflict"}
	}
	unknown := func() Result { return p.report("unknown", path, live) }
	if live, ok = read(ctx, next, old); !ok || !maps.Equal(live, p.before) {
		return unknown()
	}
	_, err := m.run(ctx, "exportfs", "-ra")
	check, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	live, ok = read(check, next, old)
	if !ok {
		return unknown()
	}
	if err == nil && maps.Equal(live, p.after) {
		if !m.savePrevious(filePath, p.history, old) || !m.matches(filePath, next) || !m.remove(backup, old) {
			return p.report("unknown", path, live)
		}
		return p.report("ok", path, live)
	}
	prior := live
	if live, ok = read(check, next, old); !ok || !maps.Equal(prior, live) || !exchange() {
		return unknown()
	}
	if live, ok = read(check, old, next); !ok || !maps.Equal(prior, live) {
		return unknown()
	}
	_, err = m.run(check, "exportfs", "-ra")
	live, ok = read(check, old, next)
	if !ok {
		return unknown()
	}
	if err != nil || !maps.Equal(live, p.before) || !m.remove(backup, next) {
		return p.report("unknown", path, live)
	}
	return p.report("restored", path, live)
}
