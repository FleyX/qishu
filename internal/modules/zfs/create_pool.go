package zfs

import (
	"context"
	"encoding/json"
	"os"
	"qishu/internal/modules/disks"
	"regexp"
	"strings"
	"time"
)

type PoolDisk struct {
	Name   string `json:"name"`
	Target string `json:"target"`
}
type PoolGroup struct {
	Kind    string     `json:"kind"`
	Members []PoolDisk `json:"members"`
}
type PoolCreation struct {
	Compatibility string      `json:"compatibility,omitempty"`
	Mode          string      `json:"mode,omitempty"`
	PoolID        string      `json:"poolID,omitempty"`
	Vdev          string      `json:"vdev,omitempty"`
	Check         string      `json:"check,omitempty"`
	Name          string      `json:"name"`
	Groups        []PoolGroup `json:"groups"`
	AllowWake     bool        `json:"allowWake"`
	Confirmed     bool        `json:"confirmed"`
	Ticket        string      `json:"ticket"`
}
type CreationReport struct {
	Replacing string           `json:"replacing,omitempty"`
	PoolID    string           `json:"poolID,omitempty"`
	Layout    []ExpansionGroup `json:"layout,omitempty"`
	Size      uint64           `json:"size,omitempty"`
	Check     string           `json:"check,omitempty"`
	Progress  *Scan            `json:"progress,omitempty"`
	Code      string           `json:"code"`
	Ticket    string           `json:"ticket,omitempty"`
	Capacity  uint64           `json:"capacity,omitempty"`
	Tolerance int              `json:"tolerance"`
}

var reservedPool = regexp.MustCompile("^(mirror|raidz|draid|spare|log|cache|special|dedup|c[0-9])")
var minimum = map[string]int{"single": 1, "stripe": 2, "mirror": 2, "raidz1": 2, "raidz2": 3, "raidz3": 4, "log": 1, "cache": 1, "spare": 1}

func (q PoolCreation) Valid() bool {
	if q.Compatibility != "" && (q.Mode != "" || q.Compatibility != "off" && q.Compatibility != "legacy") {
		return false
	}
	if q.Mode == "inspect" || q.Mode == "check" {
		return q.AllowWake && !q.Confirmed && q.Ticket == "" && len(q.Groups) == 0 && poolName.MatchString(q.Name) && len(q.Name) <= 63 && q.Vdev == "" && (q.Mode == "inspect" && q.PoolID == "" && q.Check == "" || q.Mode == "check" && guid(q.PoolID) && validCheck(q.Check))
	}
	if q.Mode == "" && (q.Check != "" || q.PoolID != "" || q.Vdev != "") {
		return false
	}
	if q.Mode != "" {
		if q.Confirmed && !validCheck(q.Check) || !q.Confirmed && q.Check != "" || !guid(q.PoolID) || len(q.Groups) != 1 {
			return false
		}
		k := q.Groups[0].Kind
		switch q.Mode {
		case "add":
			if q.Vdev != "" || k != "single" && k != "mirror" && k != "raidz1" && k != "raidz2" && k != "raidz3" {
				return false
			}
		case "convert", "extend", "replace", "widen":
			if !guid(q.Vdev) || k != "single" {
				return false
			}
		default:
			return false
		}
	}
	if !q.AllowWake || !poolName.MatchString(q.Name) || len(q.Name) > 63 || reservedPool.MatchString(q.Name) || len(q.Groups) == 0 || q.Confirmed != version.MatchString(q.Ticket) || !q.Confirmed && q.Ticket != "" {
		return false
	}
	seen := map[string]bool{}
	aux := map[string]bool{}
	for i, g := range q.Groups {
		n := len(g.Members)
		if minimum[g.Kind] == 0 || n < minimum[g.Kind] || g.Kind == "single" && n != 1 {
			return false
		}
		switch g.Kind {
		case "log", "cache", "spare":
			if i == 0 || aux[g.Kind] {
				return false
			}
			aux[g.Kind] = true
		default:
			if len(aux) > 0 || i > 0 && (g.Kind != q.Groups[0].Kind || n != len(q.Groups[0].Members) || g.Kind == "single" || g.Kind == "stripe") {
				return false
			}
		}
		for _, m := range g.Members {
			if seen[m.Name] || seen[m.Target] || !(disks.Initialization{Name: m.Name, Target: m.Target, AllowWake: q.AllowWake}).Valid() {
				return false
			}
			seen[m.Name] = true
			seen[m.Target] = true
		}
	}
	return len(seen) <= 64
}

func (q PoolCreation) Intent() string {
	s := q.Name
	if q.Compatibility != "" {
		s += " compatibility=" + q.Compatibility
	}
	if q.Mode != "" {
		s += " " + q.Mode + " " + q.PoolID + " " + q.Vdev
	}
	for _, g := range q.Groups {
		s += " " + g.Kind
		for _, m := range g.Members {
			s += " " + m.Name + "@" + m.Target
		}
	}
	return s
}

type poolCandidate struct {
	Disk        disks.Disk
	Path, Proof string
}

func (q PoolCreation) plan(c map[string]poolCandidate) ([]string, CreationReport) {
	args := []string{"-m", "none", q.Name}
	if q.Compatibility != "" {
		args = append([]string{"-o", "compatibility=" + q.Compatibility}, args...)
	}
	return q.vdevPlan(c, args)
}

func (q PoolCreation) vdevPlan(c map[string]poolCandidate, args []string) ([]string, CreationReport) {
	r := CreationReport{Code: "preview"}
	for _, g := range q.Groups {
		if g.Kind != "stripe" && g.Kind != "single" {
			args = append(args, g.Kind)
		}
		smallest := ^uint64(0)
		for _, m := range g.Members {
			v := c[m.Name]
			args = append(args, v.Path)
			smallest = min(smallest, uint64(*v.Disk.Capacity))
		}
		n := len(g.Members)
		switch g.Kind {
		case "cache", "log", "spare":
			continue
		case "mirror":
			r.Tolerance = n - 1
		case "raidz1", "raidz2", "raidz3":
			r.Tolerance = minimum[g.Kind] - 1
		}
		units := uint64(n - r.Tolerance)
		if smallest > (^uint64(0)-r.Capacity)/units {
			return nil, CreationReport{Code: "blocked"}
		}
		r.Capacity += smallest * units
	}
	r.Ticket = fingerprint([]any{q.Intent(), c})
	return args, r
}

func CreatePool(ctx context.Context, q PoolCreation, approve func(context.Context) func() bool) CreationReport {
	blocked := CreationReport{Code: "blocked"}
	if !q.Valid() || ctx.Err() != nil {
		return blocked
	}
	if q.Mode != "" {
		return expand(ctx, q, approve)
	}
	c, topologyID, ok := q.candidates(ctx, true)
	if !ok {
		return blocked
	}
	args, r := q.plan(c)
	if args == nil {
		return blocked
	}
	if q.Confirmed && r.Ticket != q.Ticket {
		return CreationReport{Code: "changed"}
	}
	for _, v := range c {
		if !disks.SamePoolDisk(v.Disk, v.Path) {
			return blocked
		}
	}
	if !q.Confirmed {
		if _, e := invoke(ctx, poolTool, append([]string{"create", "-n"}, args...)...); e != nil {
			return blocked
		}
		return r
	}
	again, e := invoke(ctx, poolTool, "status", "-j", "-p", "-P")
	if e != nil || initializationTopology(again) != topologyID {
		return blocked
	}
	for _, v := range c {
		if disks.ReplacementPath(v.Disk) != v.Path || !disks.Blank(ctx, v.Disk, v.Path) {
			return blocked
		}
	}
	if !poolWriteAllowed(ctx, c, approve, disks.SamePoolDisk) {
		return blocked
	}
	unknown := CreationReport{Code: "unknown"}
	if _, e := invoke(ctx, poolTool, append([]string{"create"}, args...)...); e != nil {
		return unknown
	}
	status, e := invoke(ctx, poolTool, "status", "-j", "-p", q.Name)
	pool := createdPool(status)
	if e != nil || !q.matches(pool, c, resolver(ctx, disks.New("native"), os.Readlink)) {
		return unknown
	}
	for _, v := range c {
		if !disks.SamePoolDisk(v.Disk, v.Path) {
			return unknown
		}
	}
	if q.Compatibility != "" {
		f := readFeatures(ctx, q.Name)
		if f == nil || f.Compatibility != q.Compatibility || pool.GUID != f.ID {
			return unknown
		}
		for _, state := range f.States {
			if state == "unsupported" || (state == "disabled") != (q.Compatibility == "legacy") {
				return unknown
			}
		}
	}
	return CreationReport{Code: "complete"}
}

func children(raw json.RawMessage) []record {
	var out []record
	if each(raw, func(_ int, n record) error { out = append(out, n); return nil }) != nil {
		return nil
	}
	return out
}

func createdPool(raw []byte) record {
	var doc struct{ Pools json.RawMessage }
	if json.Unmarshal(raw, &doc) != nil {
		return record{}
	}
	pools := children(doc.Pools)
	if len(pools) != 1 {
		return record{}
	}
	return pools[0]
}

// 分组、校验级别和每个叶子的稳定路径均应匹配，不能仅按池名或成员总数报成功。
func (q PoolCreation) matches(p record, c map[string]poolCandidate, resolve func(string) string) bool {
	roots := children(p.Vdevs)
	if p.Name != q.Name || p.State != "ONLINE" || !guid(p.GUID) || p.Special != nil || p.Dedup != nil || len(roots) != 1 {
		return false
	}
	root := roots[0]
	if root.Name != p.Name || root.Kind != "root" || root.VdevGUID != p.GUID || root.State != "ONLINE" {
		return false
	}
	seen := map[string]bool{p.GUID: true}
	data := children(root.Vdevs)
	aux := map[string]json.RawMessage{"cache": p.L2cache, "log": p.Logs, "spare": p.Spares}
	for _, g := range q.Groups {
		var leaves []record
		switch g.Kind {
		case "log", "cache", "spare":
			leaves = children(aux[g.Kind])
			delete(aux, g.Kind)
		case "stripe", "single":
			leaves = data
			data = nil
		default:
			if len(data) == 0 {
				return false
			}
			v := data[0]
			data = data[1:]
			if seen[v.VdevGUID] || !guid(v.VdevGUID) || v.State != "ONLINE" || !strings.HasPrefix(v.Name, g.Kind+"-") || !(v.Kind == "mirror" && g.Kind == "mirror" || v.Kind == "raidz" && strings.HasPrefix(g.Kind, "raidz")) {
				return false
			}
			seen[v.VdevGUID] = true
			leaves = children(v.Vdevs)
		}
		if len(leaves) != len(g.Members) {
			return false
		}
		for i, m := range g.Members {
			v := leaves[i]
			if seen[v.VdevGUID] || !wholeMember(v) || resolve(v.ID) != m.Name || v.Kind != "disk" || v.Vdevs != nil || !guid(v.VdevGUID) || v.Path != c[m.Name].Path+"-part1" || !(v.State == "ONLINE" || g.Kind == "spare" && v.State == "AVAIL") {
				return false
			}
			seen[v.VdevGUID] = true
		}
	}
	for _, a := range aux {
		if a != nil {
			return false
		}
	}
	return len(data) == 0
}

func poolWriteAllowed(ctx context.Context, c map[string]poolCandidate, approve func(context.Context) func() bool, same func(disks.Disk, string) bool) bool {
	if approve == nil || ctx.Err() != nil {
		return false
	}
	valid := approve(ctx)
	if valid == nil {
		return false
	}
	// 等待面板核准期间，稳定链接或整盘实例也可能变化。
	for _, v := range c {
		if !same(v.Disk, v.Path) {
			return false
		}
	}
	deadline, ok := ctx.Deadline()
	if !valid() || ctx.Err() != nil || !ok || !time.Now().Before(deadline) {
		return false
	}
	return true
}

func (q PoolCreation) candidates(ctx context.Context, creating bool) (map[string]poolCandidate, string, bool) {
	raw, e := invoke(ctx, poolTool, "status", "-j", "-p", "-P")
	var doc struct{ Pools map[string]record }
	if e != nil || json.Unmarshal(raw, &doc) != nil || doc.Pools == nil {
		return nil, "", false
	}
	if _, ok := doc.Pools[q.Name]; ok && creating {
		return nil, "", false
	}
	topologyID := initializationTopology(raw)
	owner := func(name string) string {
		if !noOtherOwner(raw, topology{}, name, resolver(ctx, disks.New("native"), os.Readlink)) {
			return ""
		}
		return topologyID
	}
	c := map[string]poolCandidate{}
	for _, g := range q.Groups {
		for _, m := range g.Members {
			d, id := disks.PoolCandidate(ctx, disks.Initialization{Name: m.Name, Target: m.Target, AllowWake: q.AllowWake}, owner)
			if id == "" {
				return nil, "", false
			}
			c[m.Name] = poolCandidate{d, disks.ReplacementPath(d), id}
		}
	}
	return c, topologyID, topologyID != ""
}
