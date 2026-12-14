package zfs

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"qishu/internal/modules/disks"
)

type Replacement struct {
	Pool      string `json:"pool"`
	Position  string `json:"position"`
	Revision  string `json:"revision"`
	Target    string `json:"target"`
	AllowWake bool   `json:"allowWake"`
	Member    string `json:"member"`
	PoolID    string `json:"poolId"`
	Ticket    string `json:"ticket"`
	Confirmed bool   `json:"confirmed"`
}
type ReplacementReport struct {
	Proof    string `json:"proof,omitempty"`
	Code     string `json:"code"`
	Position string `json:"position,omitempty"`
	Member   string `json:"member,omitempty"`
	PoolID   string `json:"poolId,omitempty"`
	Target   string `json:"target,omitempty"`
	Minimum  uint64 `json:"minimum,omitempty"`
	Capacity uint64 `json:"capacity,omitempty"`
	Ticket   string `json:"ticket,omitempty"`
	Health   string `json:"health,omitempty"`
}

var partitionSuffix = regexp.MustCompile(`-part[0-9]+$`)
var dataPosition = regexp.MustCompile(`^data\.0(\.[0-9]{1,6}){1,2}$`)

func guid(s string) bool {
	id, e := strconv.ParseUint(s, 10, 64)
	return e == nil && id > 0 && strconv.FormatUint(id, 10) == s
}
func (q Replacement) Valid() bool {
	if !poolName.MatchString(q.Pool) || len(q.Pool) > 255 || !dataPosition.MatchString(q.Position) || !version.MatchString(q.Target) || !version.MatchString(q.Revision) || !q.AllowWake {
		return false
	}
	if q.Confirmed {
		return version.MatchString(q.Ticket) && guid(q.Member) && guid(q.PoolID)
	}
	return q.Member == "" && q.PoolID == "" && q.Ticket == ""
}

const poolTool = "/usr/sbin/zpool"

type topology struct {
	pool  record
	nodes map[string]record
}

func readTopology(ctx context.Context, pool string) (topology, error) {
	t := topology{nodes: map[string]record{}}
	raw, e := invoke(ctx, poolTool, "status", "-j", "-p", pool)
	var doc struct{ Pools map[string]record }
	if e != nil || json.Unmarshal(raw, &doc) != nil || len(doc.Pools) != 1 {
		return t, invalid
	}
	t.pool = doc.Pools[pool]
	if t.pool.Name != pool || !guid(t.pool.GUID) {
		return t, invalid
	}
	var walk func(json.RawMessage, string) error
	walk = func(raw json.RawMessage, parent string) error {
		if strings.Count(parent, ".") > 8 {
			return invalid
		}
		return each(raw, func(i int, n record) error {
			pos := fmt.Sprintf("%s.%d", parent, i)
			t.nodes[pos] = n
			if n.Vdevs != nil {
				return walk(n.Vdevs, pos)
			}
			return nil
		})
	}
	err := walk(t.pool.Vdevs, "data")
	return t, err
}

// 绑定所有成员及其状态，排除会随普通读写变化的空间统计。
func (t topology) identity() string {
	nodes := map[string][]any{}
	for pos, n := range t.nodes {
		nodes[pos] = []any{n.Kind, n.ID, n.VdevGUID, n.State, n.Name, n.Path, n.Class, n.Required, n.Total}
	}
	return fingerprint(nodes)
}

func (t topology) check(q Replacement, resolve func(string) string) (map[string]bool, uint64, bool) {
	p := t.pool
	s := scan(p)
	old := t.nodes[q.Position]
	if !t.supported() || !s.Idle() || s.Revision != q.Revision || !simpleData(p) || old.Kind != "disk" {
		return nil, 0, false
	}
	parent := q.Position[:strings.LastIndex(q.Position, ".")]
	if old.Required == nil || *old.Required == 0 || *old.Required > 1<<63 {
		return nil, 0, false
	}
	// 叶节点的 rep_dev_size 已含标签，整盘另为 GPT 和保留分区留空间。
	minimum := *old.Required + (10 << 20)
	group := t.nodes[parent]
	if group.Kind == "raidz" {
		// RAIDZ 的顶层容量跨越多块盘，不能用于判断单盘是否足够。
		expected := "ONLINE"
		if old.State != "ONLINE" {
			expected = "DEGRADED"
		}
		if p.State != expected || group.State != expected || t.nodes["data.0"].State != expected {
			return nil, 0, false
		}
	} else {
		total := old.Total
		if group.Kind == "mirror" {
			total = group.Total
		}
		if total == nil || *total == 0 || *total > 1<<63 {
			return nil, 0, false
		}
		minimum = max(minimum, *total+(16<<20))
	}
	members := map[string]bool{}

	peer := false
	for pos, n := range t.nodes {
		if pos == "data.0" || n.Kind == "mirror" || n.Kind == "raidz" {
			if n.Vdevs == nil || n.State != "ONLINE" && n.State != "DEGRADED" {
				return nil, 0, false
			}
			continue
		}
		if group.Kind == "raidz" && pos != q.Position && !healthyPeer(n) {
			return nil, 0, false
		}
		name := resolve(n.ID)
		if name != resolve(n.Name+"-part1") {
			return nil, 0, false
		}
		if pos == q.Position && parent != "data.0" && (n.State == "OFFLINE" || n.State == "FAULTED" || n.State == "CANT_OPEN" || n.State == "REMOVED" || n.State == "UNAVAIL") {
			if name == "" {
				continue
			}
		} else if n.State != "ONLINE" || name == "" {
			return nil, 0, false
		}
		if members[name] {
			return nil, 0, false
		}
		members[name] = true
		if pos != q.Position && strings.HasPrefix(pos, parent+".") {
			peer = true
		}
	}
	return members, minimum, parent == "data.0" || peer
}

func healthyPeer(n record) bool {
	return n.State == "ONLINE" && n.Read != nil && *n.Read == 0 &&
		n.Write != nil && *n.Write == 0 && n.Checksum != nil && *n.Checksum == 0
}

func Replace(ctx context.Context, q Replacement) ReplacementReport {
	fail := ReplacementReport{Code: "blocked"}
	if !q.Valid() {
		return fail
	}
	if _, err := os.Stat("/sys/module/zfs"); err != nil {
		return fail
	}
	t, e := readTopology(ctx, q.Pool)
	if e != nil {
		return fail
	}
	resolve := resolver(ctx, disks.New("native"), os.Readlink)
	members, minimum, ok := t.check(q, resolve)
	if !ok {
		return ReplacementReport{Code: "poolChanged"}
	}
	old := t.nodes[q.Position]
	if q.Confirmed && (t.pool.GUID != q.PoolID || old.VdevGUID != q.Member) {
		return ReplacementReport{Code: "poolChanged"}
	}
	inv, e := disks.New("native")(ctx, true)
	if e != nil || inv.Partial {
		return fail
	}
	var d disks.Disk
	for _, item := range inv.Items {
		if item.Fingerprint == q.Target {
			if d.Name != "" {
				return fail
			}
			d = item
		}
	}
	path := disks.ReplacementPath(d)
	if path == "" || members[d.Name] || sameDisk(old.ID, path, d.Name) || sameDisk(old.Name, path, d.Name) || *d.Capacity < minimum {
		return ReplacementReport{Code: "targetChanged"}
	}
	members[d.Name] = true
	id, e := disks.PoolDevices(ctx, members)
	if e != nil {
		return fail
	}
	props, e := invoke(ctx, poolTool, "get", "-Hp", "-o", "value", "guid,bootfs,readonly,altroot", q.Pool)
	if e != nil || string(props) != t.pool.GUID+"\n-\noff\n-\n" {
		return fail
	}
	r := ReplacementReport{Code: "preview", Position: q.Position, Member: old.VdevGUID, PoolID: t.pool.GUID, Target: q.Target, Minimum: minimum, Capacity: *d.Capacity, Health: t.pool.State}
	r.Ticket = fingerprint([]any{r, q.Revision, q.Pool, id, path, d.Sequence, t.identity()})
	if q.Confirmed && q.Ticket != r.Ticket || ctx.Err() != nil {
		return ReplacementReport{Code: "changed"}
	}
	if !exclusiveTarget(ctx, t, d.Name) || !disks.Blank(ctx, d, path) {
		return ReplacementReport{Code: "occupied"}
	}
	after, e := readTopology(ctx, q.Pool)
	if e != nil || after.identity() != t.identity() || !exclusiveTarget(ctx, after, d.Name) {
		return ReplacementReport{Code: "poolChanged"}
	}
	if _, _, ok := after.check(q, resolve); !ok {
		return ReplacementReport{Code: "poolChanged"}
	}
	again, e := disks.PoolDevices(ctx, members)
	if e != nil || again != id || disks.ReplacementPath(d) != path {
		return ReplacementReport{Code: "targetChanged"}
	}
	if !q.Confirmed {
		return r
	}
	if ctx.Err() != nil {
		return fail
	}
	// 恢复只能查询，命令即使超时也不能重放。
	start := time.Now().Unix()
	_, e = invoke(ctx, poolTool, "replace", q.Pool, q.Member, path)
	r.Code = "unknown"
	r.Ticket = ""
	if e == nil {
		r.Code = "accepted"
		// 只能在提交后立即取证。断线恢复时不得用更晚的扫描补签。
		if current, err := readTopology(ctx, q.Pool); err == nil {
			s := scan(current.pool)
			if current.surroundings(q.Position) == t.surroundings(q.Position) && s.Started >= start && s.Started > scan(t.pool).Started && s.Started <= time.Now().Unix() {
				r.Proof, _ = current.observe(ctx, q)
			}
		}
	}
	return r
}

// 离线的分区链接可能已消失，仍要核对整盘别名。
func sameDisk(id, path, name string) bool {
	base := partitionSuffix.ReplaceAllString(id, "")
	if !byID.MatchString(base) {
		return true
	}
	link, e := os.Readlink("/dev/disk/by-id/" + base)
	if e == nil {
		return link == "../../"+name
	}
	if !os.IsNotExist(e) {
		return true
	}
	return strings.TrimPrefix(path, "/dev/disk/by-id/") == base
}
