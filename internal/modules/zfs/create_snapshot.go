package zfs

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

type SnapshotSpec struct {
	Dataset   string `json:"dataset"`
	Name      string `json:"name"`
	Recursive bool   `json:"recursive"`
}
type SnapshotTarget struct {
	Dataset  string `json:"dataset"`
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	State    string `json:"state"`
	Evidence string `json:"evidence,omitempty"`
}
type SnapshotPlan struct {
	SnapshotSpec
	PoolID  string           `json:"poolId"`
	Items   []SnapshotTarget `json:"items"`
	Version string           `json:"version"`
}
type SnapshotFrame struct {
	SnapshotPlan
	Owner     string `json:"owner"`
	Confirmed bool   `json:"confirmed"`
	Review    bool   `json:"review"`
	Wake      string `json:"wake,omitempty"`
}
type SnapshotResult struct {
	SnapshotPlan
	Code string `json:"code"`
	Wake string `json:"wake,omitempty"`
}

var snapshotShort = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_.:-]*$")

func (f SnapshotFrame) Valid() bool {
	pool, _, _ := strings.Cut(f.Dataset, "/")
	if !version.MatchString(f.Owner) || !poolName.MatchString(pool) || !datasetName.MatchString(f.Dataset) || !snapshotShort.MatchString(f.Name) || len(f.Dataset)+1+len(f.Name) > 255 {
		return false
	}
	for part := range strings.SplitSeq(f.Dataset, "/") {
		if part == "." || part == ".." || strings.TrimSpace(part) != part {
			return false
		}
	}
	if f.Wake != "" && (!version.MatchString(f.Wake) || f.Confirmed) {
		return false
	}
	if !f.Review && !f.Confirmed {
		return f.Version == "" && f.PoolID == "" && len(f.Items) == 0
	}
	if f.Review == f.Confirmed || !guid(f.PoolID) || !version.MatchString(f.Version) || len(f.Items) == 0 || f.Items[0].Dataset != f.Dataset {
		return false
	}
	for i, t := range f.Items {
		if !datasetName.MatchString(t.Dataset) || !inside(t.Dataset, f.Dataset) || i > 0 && (!f.Recursive || t.Dataset <= f.Items[i-1].Dataset) || !guid(t.ID) || t.State != "pending" || t.Evidence != "" || t.Kind != "filesystem" && t.Kind != "volume" {
			return false
		}
	}
	return true
}

type snapshotPermission struct {
	binding string
	until   time.Time
}
type SnapshotGrants struct {
	mu      sync.Mutex
	tickets map[string]snapshotPermission
}

func (g *SnapshotGrants) issue(binding string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.tickets == nil {
		g.tickets = map[string]snapshotPermission{}
	}
	now := time.Now()
	for k, t := range g.tickets {
		if !now.Before(t.until) {
			delete(g.tickets, k)
		}
	}
	if len(g.tickets) >= 512 {
		return ""
	}
	key := fingerprint(rand.Text())
	g.tickets[key] = snapshotPermission{binding, now.Add(2 * time.Minute)}
	return key
}
func (g *SnapshotGrants) consume(key, binding string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	t, ok := g.tickets[key]
	if !ok || t.binding != binding {
		return false
	}
	delete(g.tickets, key)
	return time.Now().Before(t.until)
}

type snapshotTree struct {
	datasets  map[string]SnapshotTarget
	snapshots map[string]string
	markers   map[string]string
}

func parseSnapshotTree(p Pool, raw string) (snapshotTree, error) {
	tree := snapshotTree{map[string]SnapshotTarget{}, map[string]string{}, map[string]string{}}
	seen := map[string]bool{}
	var rows []string
	for line := range strings.SplitSeq(strings.TrimSuffix(raw, "\n"), "\n") {
		cols := strings.Split(line, "\t")
		if len(cols) != 7 || cols[6] != "-" && !version.MatchString(cols[6]) {
			return tree, invalid
		}
		rows = append(rows, strings.Join(cols[:6], "\t"))
		if cols[1] == "snapshot" {
			tree.markers[cols[0]] = cols[6]
			continue
		}
		if seen[cols[2]] {
			return tree, invalid
		}
		seen[cols[2]] = true
		tree.datasets[cols[0]] = SnapshotTarget{Dataset: cols[0], Kind: cols[1], ID: cols[2], State: "pending"}
	}
	items, err := parseSnapshots(p, strings.Join(rows, "\n"))
	if err != nil {
		return tree, err
	}
	for name := range tree.datasets {
		if i := strings.LastIndexByte(name, '/'); i >= 0 && tree.datasets[name[:i]].Kind != "filesystem" {
			return tree, invalid
		}
	}
	for _, s := range items {
		tree.snapshots[s.Name] = s.identity
	}
	return tree, nil
}
func (t snapshotTree) scope(q SnapshotSpec) []SnapshotTarget {
	var items []SnapshotTarget
	for name, d := range t.datasets {
		if name == q.Dataset || q.Recursive && inside(name, q.Dataset) {
			items = append(items, d)
		}
	}
	slices.SortFunc(items, func(a, b SnapshotTarget) int { return strings.Compare(a.Dataset, b.Dataset) })
	return items
}

func snapshotPool(ctx context.Context, name string) (Pool, error) {
	inv, err := New("native")(ctx)
	if err != nil || !inv.Available {
		return Pool{}, invalid
	}
	var found Pool
	for _, p := range inv.Items {
		if p.Name == name {
			if found.Name != "" || !guid(p.guid) || p.State != "ONLINE" {
				return Pool{}, invalid
			}
			found = p
		}
	}
	if found.Name == "" {
		return Pool{}, invalid
	}
	return found, nil
}
func (g *SnapshotGrants) Run(ctx context.Context, f SnapshotFrame) SnapshotResult {
	return g.readScope(ctx, f, false)
}

// ScheduleScope 仅核对计划范围，不提供执行原生写入的回调。
func (g *SnapshotGrants) ScheduleScope(ctx context.Context, f SnapshotFrame) SnapshotResult {
	if f.Review {
		return SnapshotResult{Code: "invalid"}
	}
	return g.readScope(ctx, f, true)
}

func (g *SnapshotGrants) readScope(ctx context.Context, f SnapshotFrame, schedule bool) SnapshotResult {
	if !f.Valid() {
		return SnapshotResult{Code: "invalid"}
	}
	pool, _, _ := strings.Cut(f.Dataset, "/")
	p, err := snapshotPool(ctx, pool)
	if err != nil {
		return SnapshotResult{Code: "unavailable"}
	}
	safe := safePool(p, os.ReadFile)
	var execute func([]string) error
	if !schedule {
		execute = func(args []string) error { _, err := invoke(ctx, zfsTool, args...); return err }
	}
	return g.run(f, p.guid, safe, func() (snapshotTree, error) {
		raw, err := invoke(ctx, zfsTool, "list", "-Hpr", "-t", "filesystem,volume,snapshot", "-o", "name,type,guid,createtxg,creation,used,org.qishu:operation", pool)
		after, e := snapshotPool(ctx, pool)
		if err != nil || e != nil || after.guid != p.guid || safe && f.Wake == "" && !safePool(after, os.ReadFile) {
			return snapshotTree{}, invalid
		}
		return parseSnapshotTree(p, string(raw))
	}, execute)
}

func (g *SnapshotGrants) run(f SnapshotFrame, pool string, safe bool, read func() (snapshotTree, error), execute func([]string) error) SnapshotResult {
	fail := func(code string) SnapshotResult { return SnapshotResult{Code: code} }
	if !f.Valid() {
		return fail("invalid")
	}
	if f.Confirmed {
		plan := f.SnapshotPlan
		plan.Version = ""
		if !g.consume(f.Version, fingerprint([]any{f.Owner, plan, safe})) {
			return fail("expired")
		}
	} else {
		wake := f.Wake
		f.Wake = ""
		binding := fingerprint([]any{"wake", pool, f})
		if wake != "" {
			if !g.consume(wake, binding) {
				return fail("expired")
			}
		} else if !safe {
			key := g.issue(binding)
			if key == "" {
				return fail("unavailable")
			}
			return SnapshotResult{Code: "wake", Wake: key}
		}
	}
	if f.PoolID != "" && pool != f.PoolID {
		return fail("changed")
	}
	tree, err := read()
	if err != nil {
		return fail("unavailable")
	}
	if f.Review {
		return verifySnapshot(f.SnapshotPlan, tree, false)
	}
	items := tree.scope(f.SnapshotSpec)
	if len(items) == 0 || items[0].Dataset != f.Dataset || f.Recursive && items[0].Kind != "filesystem" || f.Confirmed && !slices.Equal(items, f.Items) {
		return fail("changed")
	}
	plan := SnapshotPlan{SnapshotSpec: f.SnapshotSpec, PoolID: pool, Items: items}
	// 单次显式提交所有名称，避免 -r 将核对后新增的后代带入操作。
	args := []string{"snapshot", "-o", "org.qishu:operation=" + fingerprint(f.Version)}
	for _, t := range items {
		name := t.Dataset + "@" + f.Name
		if len(name) > 255 {
			return fail("invalid")
		}
		if execute != nil && tree.snapshots[name] != "" {
			return fail("conflict")
		}
		args = append(args, name)
	}
	if !f.Confirmed {
		b, e := json.Marshal(plan)
		if e != nil || len(b) > 96<<10 {
			return fail("limit")
		}
		plan.Version = g.issue(fingerprint([]any{f.Owner, plan, safe}))
		if plan.Version == "" {
			return fail("unavailable")
		}
		return SnapshotResult{SnapshotPlan: plan, Code: "preview"}
	}
	if execute == nil {
		return SnapshotResult{SnapshotPlan: plan, Code: "ok"}
	}
	err = execute(args)
	after, e := read()
	if e != nil {
		return fail("unknown")
	}
	return verifySnapshot(f.SnapshotPlan, after, err == nil)
}

func verifySnapshot(plan SnapshotPlan, tree snapshotTree, success bool) SnapshotResult {
	out := SnapshotResult{SnapshotPlan: plan, Code: "unknown"}
	out.Items = slices.Clone(plan.Items)
	complete := slices.Equal(plan.Items, tree.scope(plan.SnapshotSpec))
	txg := ""
	for i, t := range plan.Items {
		item := &out.Items[i]
		item.State = "unknown"
		if tree.datasets[t.Dataset] != t {
			complete = false
			continue
		}
		name := t.Dataset + "@" + plan.Name
		id := tree.snapshots[name]
		if id == "" {
			item.State = "absent"
			complete = false
			continue
		}
		if tree.markers[name] != fingerprint(plan.Version) {
			complete = false
			continue
		}
		parts := strings.Split(id, ":")
		if txg != "" && txg != parts[3] {
			return SnapshotResult{Code: "unknown"}
		}
		txg = parts[3]
		item.Evidence = id
		if success {
			item.State = "created"
		}
	}
	if complete && success {
		out.Code = "ok"
	}
	return out
}
