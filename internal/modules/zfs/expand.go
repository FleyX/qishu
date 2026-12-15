package zfs

import (
	"context"
	"os"
	"path/filepath"
	"qishu/internal/modules/disks"
	"slices"
	"strconv"
	"strings"
)

type ExpansionGroup struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Members []string `json:"members"`
	Leaves  []string `json:"leaves"`
}

func expansionLayout(t topology) (CreationReport, bool) {
	p := t.pool
	r := CreationReport{PoolID: p.GUID, Progress: scan(p), Code: "inspected"}
	roots := children(p.Vdevs)
	if !simpleData(p) || len(roots) != 1 {
		return r, false
	}
	root := roots[0]
	if root.Class != "normal" || root.Kind != "root" || root.VdevGUID != p.GUID || root.Name != p.Name || root.Total == nil || *root.Total == 0 {
		return r, false
	}
	r.Size = *root.Total
	seen := map[string]bool{p.GUID: true}
	acceptLeaf := func(l record) bool {
		if l.Kind != "disk" || l.Class != "normal" || l.Vdevs != nil || !wholeMember(l) || !guid(l.VdevGUID) || seen[l.VdevGUID] || seen[l.Name] {
			return false
		}
		seen[l.VdevGUID], seen[l.Name] = true, true
		return true
	}
	for _, v := range children(root.Vdevs) {
		g := ExpansionGroup{ID: v.VdevGUID, Kind: v.Kind}
		leaves := children(v.Vdevs)
		if v.Kind == "disk" || v.Kind == "replacing" {
			g.Kind = "single"
			leaves = []record{v}
		} else {
			if !groupName.MatchString(v.Name) || !guid(g.ID) || seen[g.ID] || v.Class != "normal" {
				return r, false
			}
			seen[g.ID] = true
			g.Kind, _, _ = strings.Cut(v.Name, "-")
			if v.Kind != "mirror" && v.Kind != "raidz" || !strings.HasPrefix(g.Kind, v.Kind) || len(leaves) < minimum[g.Kind] {
				return r, false
			}
		}
		for _, l := range leaves {
			if l.Kind == "replacing" {
				pair := children(l.Vdevs)
				if l.Class != "normal" || !guid(l.VdevGUID) || seen[l.VdevGUID] || r.Replacing != "" || len(pair) != 2 {
					return r, false
				}
				seen[l.VdevGUID] = true
				if !acceptLeaf(pair[0]) {
					return r, false
				}
				r.Replacing = pair[0].VdevGUID
				l = pair[1]
				if g.Kind == "single" {
					g.ID = l.VdevGUID
				}
			}
			if !acceptLeaf(l) {
				return r, false
			}
			g.Members = append(g.Members, l.Name)
			g.Leaves = append(g.Leaves, l.VdevGUID)
		}
		r.Layout = append(r.Layout, g)
	}
	return r, len(r.Layout) > 0
}

// 只读核对只携带预期摘要、目标序号、原容量和原扫描摘要，不保存可重放的命令。
func validCheck(s string) bool {
	f := strings.Split(s, ".")
	if len(f) < 4 || len(f) > 6 || !version.MatchString(f[0]) || !version.MatchString(f[3]) || !guid(f[2]) {
		return false
	}
	i, e := strconv.Atoi(f[1])
	if e != nil || i < -1 || i >= 65536 {
		return false
	}
	if len(f) == 4 {
		return true
	}
	if i < 0 {
		return false
	}
	if len(f) == 5 {
		return f[4] == "widen"
	}
	_, err := strconv.ParseUint(f[4], 10, 16)
	return err == nil && guid(f[5])
}

// 原生报告可能保留历史路径。核对当前稳定链接和 devid 指向同一整盘，禁止不同成员共用设备。
func expansionMembers(t topology, resolve func(string) string) bool {
	seen := map[string]bool{}
	for _, n := range t.nodes {
		if n.Kind != "disk" {
			continue
		}
		name := resolve(n.ID)
		if name == "" || seen[name] || resolve(n.Name+"-part1") != name {
			return false
		}
		seen[name] = true
	}
	return len(seen) > 0
}

func expansionResult(r CreationReport, check string, online bool) string {
	f := strings.Split(check, ".")
	i, _ := strconv.Atoi(f[1])
	size, _ := strconv.ParseUint(f[2], 10, 64)
	groups := slices.Clone(r.Layout)
	if len(groups) == 0 || i >= len(groups) {
		return "unknown"
	}
	if r.Replacing != "" && (len(f) != 6 || f[5] != r.Replacing) {
		return "unknown"
	}
	if len(f) == 6 {
		g := &groups[i]
		j, _ := strconv.Atoi(f[4])
		if j >= len(g.Leaves) || slices.Contains(g.Leaves, f[5]) {
			return "unknown"
		}
		g.Leaves = slices.Clone(g.Leaves)
		g.Leaves[j] = ""
		if g.Kind == "single" {
			g.ID = ""
		}
	} else if len(f) == 5 {
		g := &groups[i]
		if !strings.HasPrefix(g.Kind, "raidz") || len(g.Leaves) <= minimum[g.Kind] {
			return "unknown"
		}
		g.Leaves = g.Leaves[:len(g.Leaves)-1]
	} else if i < 0 {
		last := &groups[len(groups)-1]
		last.ID = ""
		last.Leaves = nil
	} else {
		g := &groups[i]
		if g.Kind != "mirror" || len(g.Leaves) < 2 {
			return "unknown"
		}
		if len(g.Leaves) == 2 {
			g.ID = ""
		}
		g.Leaves = g.Leaves[:len(g.Leaves)-1]
	}
	if fingerprint(groups) != f[0] {
		return "unknown"
	}
	s := r.Progress
	if s.Revision == "" {
		return "unknown"
	}
	if i < 0 {
		if online && r.Size > size && s.Idle() {
			return "complete"
		}
		return "unknown"
	}
	if fingerprint(s.Started) == f[3] || s.Started <= 0 {
		return "unknown"
	}
	if len(f) == 5 {
		if s.Kind != "RAIDZ" || s.reflowIndex != f[1] {
			return "unknown"
		}
		switch s.State {
		case "SCANNING", "PAUSED":
			return "running"
		case "CANCELED":
			return "failed"
		case "FINISHED":
			if online && s.Ended >= s.Started && r.Size > size {
				return "complete"
			}
		}
		return "unknown"
	}
	if s.Kind != "RESILVER" {
		return "unknown"
	}
	if s.State == "SCANNING" || s.State == "PAUSED" {
		if len(f) == 6 && r.Replacing == "" {
			return "unknown"
		}
		return "running"
	}
	if s.State == "CANCELED" || s.Errors != nil && *s.Errors > 0 {
		return "failed"
	}
	if r.Replacing == "" && online && s.State == "FINISHED" && s.Ended >= s.Started && s.Errors != nil && r.Size >= size {
		return "complete"
	}
	return "unknown"
}

func (q PoolCreation) expansionPlan(r *CreationReport, c map[string]poolCandidate) []string {
	if q.Compatibility != "" || len(q.Groups) != 1 || len(q.Groups[0].Members) == 0 {
		return nil
	}
	if q.Mode == "replace" || q.Mode == "widen" {
		path := c[q.Groups[0].Members[0].Name].Path
		if path == "" {
			return nil
		}
		return q.growthPlan(r, path)
	}
	args, estimate := q.vdevPlan(c, []string{"add", q.Name})
	if args == nil {
		return nil
	}
	g := q.Groups[0]
	next := slices.Clone(r.Layout)
	var names []string
	for _, m := range g.Members {
		names = append(names, filepath.Base(c[m.Name].Path))
	}
	index := -1
	if q.Mode == "add" {
		for _, old := range next {
			if old.Kind != g.Kind || len(old.Members) != len(names) {
				return nil
			}
		}
		next = append(next, ExpansionGroup{Kind: g.Kind, Members: names})
		r.Capacity = estimate.Capacity
		r.Tolerance = estimate.Tolerance
	} else {
		index = slices.IndexFunc(next, func(v ExpansionGroup) bool { return v.ID == q.Vdev })
		if index < 0 {
			return nil
		}
		old := &next[index]
		if q.Mode == "convert" && old.Kind != "single" || q.Mode == "extend" && old.Kind != "mirror" {
			return nil
		}
		if old.Kind == "single" {
			old.ID = ""
		}
		old.Kind = "mirror"
		old.Members = append(slices.Clone(old.Members), names...)
		r.Tolerance = len(old.Members) - 1
		args = []string{"attach", q.Name, old.Leaves[0], c[g.Members[0].Name].Path}
	}
	r.Check = strings.Join([]string{fingerprint(next), strconv.Itoa(index), strconv.FormatUint(r.Size, 10), fingerprint(r.Progress.Started)}, ".")
	return args
}

func expand(ctx context.Context, q PoolCreation, approve func(context.Context) func() bool) CreationReport {
	blocked := CreationReport{Code: "blocked"}
	unknown := CreationReport{Code: "unknown"}
	t, e := readTopology(ctx, q.Name)
	if e != nil || q.PoolID != "" && t.pool.GUID != q.PoolID {
		if q.Mode == "check" {
			return unknown
		}
		return CreationReport{Code: "changed"}
	}
	r, ok := expansionLayout(t)
	if !ok {
		if q.Mode == "check" {
			return unknown
		}
		return CreationReport{Code: "unsupported"}
	}
	originalScan := r.Progress.Revision
	flow := reflow(t.pool)
	if q.Mode == "inspect" {
		if !flow.Idle() {
			r.Progress = flow
		}
		return r
	}
	online := t.pool.State == "ONLINE"
	for _, n := range t.nodes {
		online = online && healthyPeer(n)
	}
	if q.Mode == "check" {
		if strings.HasSuffix(q.Check, ".widen") {
			r.Progress = flow
		}
		r.Code = expansionResult(r, q.Check, online)
		if r.Code != "unknown" && !expansionMembers(t, resolver(ctx, disks.New("native"), os.Readlink)) {
			r.Code = "unknown"
		}
		return r
	}
	if !online || !r.Progress.Idle() || !flow.Idle() || r.Replacing != "" {
		return CreationReport{Code: "busy"}
	}
	property, reason := growthProperty(ctx, q)
	if reason != "" {
		return CreationReport{Code: reason}
	}
	if q.Mode == "widen" {
		r.Progress = flow
	}
	p := TransferPool{Name: q.Name, ID: q.PoolID, Active: true}
	for _, g := range r.Layout {
		p.Members = append(p.Members, g.Members...)
	}
	same := func() bool {
		current, err := readTopology(ctx, q.Name)
		for _, n := range current.nodes {
			if !healthyPeer(n) {
				return false
			}
		}
		value, reason := growthProperty(ctx, q)
		latest := p
		return err == nil && current.pool.GUID == p.ID && current.pool.State == "ONLINE" &&
			simpleData(current.pool) && current.identity() == t.identity() &&
			value == property && reason == "" && reflow(current.pool).Revision == flow.Revision &&
			scan(current.pool).Revision == originalScan && propertiesForTransfer(ctx, &latest) &&
			latest.Readonly == "off" && latest.Cache == p.Cache
	}
	if !propertiesForTransfer(ctx, &p) || p.Readonly != "off" {
		return blocked
	}
	var candidates map[string]poolCandidate
	rescan := func() (transferProof, string) {
		c, inv, ok := q.candidates(ctx, false)
		if !ok || !same() {
			return transferProof{}, "blocked"
		}
		proof, code := inspectTransfer(ctx, p, inv)
		if code != "" {
			return proof, code
		}
		seq := map[string]string{}
		for _, v := range c {
			seq[v.Path] = v.Disk.Sequence
			if !disks.SamePoolDisk(v.Disk, v.Path) || !disks.Blank(ctx, v.Disk, v.Path) {
				return proof, "blocked"
			}
			proof.members = append(proof.members, func() bool { return disks.SamePoolDisk(v.Disk, v.Path) })
		}
		if q.Mode == "replace" && !largerDisk(ctx, t, q.Vdev, *c[q.Groups[0].Members[0].Name].Disk.Capacity) {
			return proof, "small"
		}
		candidates = c
		proof.revision = fingerprint([]any{proof.revision, property, flow.Revision, c, seq, q.Intent(), t.identity()})
		return proof, ""
	}
	before, code := rescan()
	if code != "" {
		return CreationReport{Code: code}
	}
	args := q.expansionPlan(&r, candidates)
	if args == nil {
		return CreationReport{Code: "unsupported"}
	}
	if q.Mode != "add" {
		required := expansionRequired(t, args[2], q.Mode == "widen")
		// rep_dev_size 含标签，整盘还需要 GPT 和保留分区。
		capacity := *candidates[q.Groups[0].Members[0].Name].Disk.Capacity
		if required == 0 || required > 1<<63 || capacity < required+(10<<20) {
			return CreationReport{Code: "small"}
		}
	} else if !q.Confirmed {
		if _, err := invoke(ctx, poolTool, append([]string{"add", "-n"}, args[1:]...)...); err != nil {
			return blocked
		}
	}
	dependencies := func() (string, string) { return transferDependencies(ctx, p) }
	deps, code := dependencies()
	if code != "" {
		return CreationReport{Code: code}
	}
	r.Ticket = fingerprint([]string{before.revision, deps, r.Check})
	r.Code = "preview"
	if !q.Confirmed {
		return r
	}
	// 依赖和全盘探测必须先于挑战。挑战后只核对原成员、新盘链接和目标池。
	if q.Check != r.Check || q.Ticket != r.Ticket || !transferAllowed(ctx, approve, before.revision, deps, rescan, dependencies, same) {
		return CreationReport{Code: "changed"}
	}
	if _, err := invoke(ctx, poolTool, args...); err != nil {
		return unknown
	}
	return expand(ctx, PoolCreation{Mode: "check", Name: q.Name, PoolID: p.ID, Check: r.Check, AllowWake: true}, nil)
}
