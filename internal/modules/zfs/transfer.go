package zfs

import (
	"context"
	"encoding/json"
	"os"
	"qishu/internal/modules/disks"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Transfer struct {
	Mode      string `json:"mode"`
	Name      string `json:"name"`
	ID        string `json:"id"`
	AllowWake bool   `json:"allowWake"`
	Ticket    string `json:"ticket"`
	Confirmed bool   `json:"confirmed"`
}
type TransferPool struct {
	Name       string   `json:"name"`
	ID         string   `json:"id"`
	Dependency string   `json:"dependency,omitempty"`
	Active     bool     `json:"active"`
	Members    []string `json:"members"`
	Readonly   string   `json:"readonly,omitempty"`
	Cache      string   `json:"cache,omitempty"`
}
type TransferReport struct {
	Features *PoolFeatures  `json:"features,omitempty"`
	Scope    *DestroyScope  `json:"scope,omitempty"`
	Code     string         `json:"code"`
	Ticket   string         `json:"ticket,omitempty"`
	Pools    []TransferPool `json:"pools,omitempty"`
}

func (q Transfer) Valid() bool {
	if !q.AllowWake {
		return false
	}
	if q.Mode == "features" {
		return poolName.MatchString(q.Name) && len(q.Name) <= 255 && q.ID == "" && !q.Confirmed && q.Ticket == ""
	}
	if q.Mode == "scan" {
		return q.Name == "" && q.ID == "" && !q.Confirmed && q.Ticket == ""
	}
	return slices.Contains([]string{"normal", "readonly", "temporary", "export", "destroy", "upgrade"}, q.Mode) && poolName.MatchString(q.Name) && len(q.Name) <= 255 && guid(q.ID) && (q.Confirmed && version.MatchString(q.Ticket) || !q.Confirmed && q.Ticket == "")
}

var groupName = regexp.MustCompile(`^(mirror|raidz[123])-[0-9]+$`)

// 只解析固定 C 语言环境的健康池。分组、缩进和顺序也进入票据。
func candidates(raw string) ([]TransferPool, bool) {
	var pools []TransferPool
	var p *TransferPool
	config, online, root := false, false, false
	for line := range strings.SplitSeq(raw, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if f[0] == "pool:" {
			if len(f) != 2 || !poolName.MatchString(f[1]) {
				return nil, false
			}
			pools = append(pools, TransferPool{Name: f[1]})
			p = &pools[len(pools)-1]
			config, online, root = false, false, false
			continue
		}
		if p == nil {
			return nil, false
		}
		if config {
			if len(f) != 2 || f[1] != "ONLINE" {
				return nil, false
			}
			if !root {
				if f[0] != p.Name {
					return nil, false
				}
				root = true
				continue
			}
			if groupName.MatchString(f[0]) {
				continue
			}
			if !byID.MatchString(f[0]) {
				return nil, false
			}
			p.Members = append(p.Members, strings.TrimSuffix(f[0], "-part1"))
		} else if f[0] == "id:" && len(f) == 2 && guid(f[1]) {
			p.ID = f[1]
		} else if f[0] == "state:" {
			online = len(f) == 2 && f[1] == "ONLINE"
		} else if f[0] == "config:" {
			if !online {
				return nil, false
			}
			config = true
		}
	}
	for _, v := range pools {
		if v.ID == "" || len(v.Members) == 0 {
			return nil, false
		}
	}
	return pools, true
}
func propertiesForTransfer(ctx context.Context, p *TransferPool) bool {
	raw, e := deleteCommand(ctx, poolTool, "", "get", "-Hp", "-o", "value", "guid,bootfs,readonly,altroot,cachefile", p.Name)
	a := strings.Split(raw, "\n")
	if e != nil || len(a) != 5 || a[0] != p.ID || a[1] != "-" || a[3] != "-" || a[2] != "on" && a[2] != "off" {
		return false
	}
	p.Readonly = a[2]
	p.Cache = a[4]
	return true
}
func transferScan(ctx context.Context) ([]TransferPool, string) {
	raw, e := invoke(ctx, poolTool, "import", "-d", "/dev/disk/by-id")
	pools, ok := candidates(string(raw))
	if e != nil || !ok {
		return nil, ""
	}
	status, e := invoke(ctx, poolTool, "status", "-j", "-p")
	var doc struct{ Pools map[string]record }
	if e != nil || json.Unmarshal(status, &doc) != nil || doc.Pools == nil {
		return nil, ""
	}
	for name, v := range doc.Pools {
		if !poolName.MatchString(name) || !guid(v.GUID) {
			return nil, ""
		}
		p := TransferPool{Name: name, ID: v.GUID, Active: true}
		if !propertiesForTransfer(ctx, &p) {
			return nil, ""
		}
		t, e := readTopology(ctx, name)
		if e != nil || t.pool.GUID != p.ID {
			return nil, ""
		}
		for _, n := range t.nodes {
			if n.Kind == "disk" {
				p.Members = append(p.Members, n.Name)
			}
		}
		slices.Sort(p.Members)
		pools = append(pools, p)
	}
	inventory := initializationTopology(status)
	if inventory == "" {
		return nil, ""
	}
	return pools, fingerprint([]string{string(raw), inventory})
}

// 只读导入不提供 txg。只在原生扫描记录完全缺席、只读属性已核对时允许移出。
func transferIdle(v record, readonly string) bool {
	return scan(v).Idle() || readonly == "on" && v.Config == "" && v.Stats == nil && reflow(v).Idle()
}

type transferProof struct {
	leaves                   map[string]string
	topology                 string
	members                  []func() bool
	paths, labels, instances []string
	revision                 string
}

func (t topology) idleTarget(p TransferPool, identity string) bool {
	return t.pool.GUID == p.ID && t.identity() == identity && simpleData(t.pool) &&
		t.pool.State == "ONLINE" && transferIdle(t.pool, p.Readonly)
}

func inspectTransfer(ctx context.Context, p TransferPool, inventory string) (transferProof, string) {
	proof := transferProof{leaves: map[string]string{}}
	var t topology
	var err error
	extra := ""
	if p.Active {
		t, err = readTopology(ctx, p.Name)
		if err != nil || t.pool.GUID != p.ID || !simpleData(t.pool) || !transferIdle(t.pool, p.Readonly) || t.pool.State != "ONLINE" {
			return proof, "busy"
		}
		count := 0
		for _, n := range t.nodes {
			if n.Kind == "disk" {
				count++
			}
		}
		if count != len(p.Members) {
			return proof, "changed"
		}
		proof.topology = t.identity()
		extra = fingerprint([]any{proof.topology, t.pool.Config, t.pool.Stats, reflow(t.pool).Revision})
	}
	resolve := resolver(ctx, disks.New("native"), os.Readlink)
	devices := map[string]bool{}
	var evidence []string
	for _, m := range p.Members {
		name := resolve(m + "-part1")
		if name == "" || devices[name] || !exclusiveTarget(ctx, t, name) {
			return proof, "blocked"
		}
		devices[name] = true
		path, id, same := disks.PoolMember(ctx, name)
		if id == "" || resolve(strings.TrimPrefix(path, "/dev/disk/by-id/")) != name {
			return proof, "blocked"
		}
		raw, e := deleteCommand(ctx, "/usr/sbin/blkid", "", "-p", "-o", "export", path)
		label := map[string]string{}
		for line := range strings.SplitSeq(raw, "\n") {
			k, v, _ := strings.Cut(line, "=")
			label[k] = v
		}
		leaf := label["UUID_SUB"]
		if e != nil || label["TYPE"] != "zfs_member" || label["UUID"] != p.ID || !guid(leaf) || slices.Contains(proof.labels, leaf) {
			return proof, "blocked"
		}
		if p.Active {
			found := false
			for _, n := range t.nodes {
				if n.Kind == "disk" && n.Name == m && n.VdevGUID == leaf && n.State == "ONLINE" && resolve(n.ID) == name {
					found = true
				}
			}
			if !found {
				return proof, "blocked"
			}
		}
		proof.leaves[path] = leaf
		proof.members = append(proof.members, same)
		proof.instances = append(proof.instances, path+"|"+leaf+"|"+id)
		proof.labels = append(proof.labels, leaf)
		proof.paths = append(proof.paths, path)
		evidence = append(evidence, id)
	}
	boot := disks.DeleteDeviceEvidence(ctx, devices)
	if boot == "" || len(devices) == 0 {
		return proof, "blocked"
	}
	slices.Sort(proof.instances)
	slices.Sort(proof.labels)
	slices.Sort(proof.paths)

	proof.revision = fingerprint([]any{inventory, p, extra, evidence, boot, proof.paths, proof.labels})
	return proof, ""
}

func (q Transfer) args(paths []string) []string {
	if q.Mode == "upgrade" || q.Mode == "export" || q.Mode == "destroy" {
		return []string{q.Mode, q.Name}
	}
	args := []string{"import", "-N"}
	for _, path := range paths {
		args = append(args, "-d", path)
	}
	if q.Mode != "normal" {
		args = append(args, "-o", "cachefile=none")
	}
	if q.Mode == "readonly" {
		args = append(args, "-o", "readonly=on")
	}
	return append(args, q.ID)
}
func selectTransfer(pools []TransferPool, q Transfer, active bool) (TransferPool, bool) {
	var p TransferPool
	for _, v := range pools {
		if v.Name == q.Name || v.ID == q.ID {
			if p.ID != "" || v.Name != q.Name || v.ID != q.ID || v.Active != active {
				return p, false
			}
			p = v
		}
	}
	return p, p.ID != ""
}
func TransferPoolState(ctx context.Context, q Transfer, approve func(context.Context) func() bool) TransferReport {
	if !q.Valid() {
		return TransferReport{Code: "blocked"}
	}
	if q.Mode == "features" {
		f := readFeatures(ctx, q.Name)
		if f == nil {
			return TransferReport{Code: "unavailable"}
		}
		return TransferReport{Code: "scanned", Features: f}
	}
	pools, inv := transferScan(ctx)
	if inv == "" {
		return TransferReport{Code: "unavailable"}
	}
	if q.Mode == "scan" {
		for i, p := range pools {
			if _, ok := selectTransfer(pools, Transfer{Name: p.Name, ID: p.ID}, p.Active); !ok {
				pools[i].Dependency = "changed"
			} else {
				_, pools[i].Dependency = transferDependencies(ctx, p)
			}
		}
		return TransferReport{Code: "scanned", Pools: pools}
	}
	upgrade := q.Mode == "upgrade"
	destroying := q.Mode == "destroy"
	active := q.Mode == "export" || destroying || upgrade
	p, ok := selectTransfer(pools, q, active)
	if !ok {
		return TransferReport{Code: "changed"}
	}
	before, code := inspectTransfer(ctx, p, inv)
	if code != "" {
		return TransferReport{Code: code}
	}
	var guard *os.File
	if destroying {
		// 独立复制任务不受设备槽约束，确认时持有复制锁直到回查完毕。
		var err error
		guard, err = replicaGuard(q.Confirmed)
		if err != nil {
			return TransferReport{Code: "blocked"}
		}
		if guard != nil {
			defer guard.Close()
		}
	}
	var scope *DestroyScope
	dependencies := func() (string, string) {
		if !destroying {
			return transferDependencies(ctx, p)
		}
		var deps, code string
		scope, deps, code = destroyDependencies(ctx, p, guard)
		return deps, code
	}
	deps, code := dependencies()
	if code != "" {
		return TransferReport{Code: code}
	}
	var features *PoolFeatures
	if upgrade {
		features = readFeatures(ctx, q.Name)
		if p.Readonly != "off" || features == nil || features.ID != p.ID || !features.Eligible {
			return TransferReport{Code: "blocked"}
		}
	}
	revision := fingerprint([]any{q.Mode, before.revision, deps, features})
	if !q.Confirmed {
		return TransferReport{Code: "preview", Features: features, Scope: scope, Ticket: revision, Pools: []TransferPool{p}}
	}
	if q.Ticket != revision || ctx.Err() != nil {
		return TransferReport{Code: "changed"}
	}
	// 完整探测和依赖查询都可能耗时，最后才向原连接请求核准。
	if !transferAllowed(ctx, approve, before.revision, deps, func() (transferProof, string) {
		latest, inventory := transferScan(ctx)
		target, ok := selectTransfer(latest, q, active)
		if !ok || inventory != inv {
			return transferProof{}, "changed"
		}
		return inspectTransfer(ctx, target, inventory)
	}, dependencies, func() bool {
		// 所有已导入池都须在核准后再排除同名替换和新启动的重排。
		if active {
			t, e := readTopology(ctx, p.Name)
			if e != nil || !t.idleTarget(p, before.topology) {
				return false
			}
		}
		if upgrade && fingerprint(readFeatures(ctx, q.Name)) != fingerprint(features) {
			return false
		}
		latest := p
		return !active || propertiesForTransfer(ctx, &latest) && latest.Readonly == p.Readonly && latest.Cache == p.Cache
	}) {
		return TransferReport{Code: "changed"}
	}
	unknown := TransferReport{Code: "unknown"}
	_, writeErr := invoke(ctx, poolTool, q.args(before.paths)...)
	if upgrade {
		after := readFeatures(ctx, q.Name)
		if writeErr != nil || !features.upgraded(after) || ctx.Err() != nil {
			return unknown
		}
		return TransferReport{Code: "complete", Features: after}
	}
	if writeErr != nil {
		return unknown
	}
	pools, inv = transferScan(ctx)
	if destroying {
		return destroyResult(ctx, q, pools, inv, before, func(path string) (string, error) { return deleteCommand(ctx, "/usr/sbin/zdb", "", "-l", path) })
	}
	after, ok := selectTransfer(pools, q, !active)
	if !ok || inv == "" {
		return unknown
	}
	actual, code := inspectTransfer(ctx, after, inv)
	if code != "" || !slices.Equal(before.paths, actual.paths) || !slices.Equal(before.instances, actual.instances) {
		return unknown
	}
	if !active && ((after.Readonly == "on") != (q.Mode == "readonly") || q.Mode != "normal" && after.Cache != "none" || q.Mode == "normal" && after.Cache != "-") {
		return unknown
	}
	if !active {
		_, after.Dependency = transferDependencies(ctx, after)
		if after.Dependency == "blocked" || ctx.Err() != nil {
			return TransferReport{Code: "unknown", Pools: []TransferPool{after}}
		}
	}
	return TransferReport{Code: "complete", Pools: []TransferPool{after}}
}

func transferAllowed(ctx context.Context, approve func(context.Context) func() bool, revision, deps string,
	rescan func() (transferProof, string), dependencies func() (string, string), samePool func() bool) bool {
	if approve == nil || ctx.Err() != nil {
		return false
	}
	final, code := rescan()
	if code != "" || final.revision != revision || len(final.members) == 0 || ctx.Err() != nil {
		return false
	}
	current, code := dependencies()
	if code != "" || current == "" || current != deps || ctx.Err() != nil {
		return false
	}
	valid := approve(ctx)
	if valid == nil || !valid() {
		return false
	}
	for _, same := range final.members {
		if !same() {
			return false
		}
	}
	deadline, ok := ctx.Deadline()
	return samePool() && valid() && ctx.Err() == nil && ok && time.Now().Before(deadline)
}
