package zfs

import (
	"context"
	"fmt"
	"maps"
	"os"
	"strings"

	"qishu/internal/modules/disks"
)

// 对比提交前后的位置与成员，防止首次取证时把并发变化一同签入。
func (t topology) surroundings(pos string) string {
	other := map[string][]string{}
	for key, n := range t.nodes {
		if key != pos && !strings.HasPrefix(key, pos+".") {
			other[key] = []string{n.Kind, n.VdevGUID, n.ID, n.Name, n.Path}
		}
	}
	return fingerprint(other)
}

// 受理时与恢复时均从原生树重建凭据。重建中的 replacing 子树收敛到最终位置，
// 其他叶节点的 GUID 和 devid 也须保持一致，不能借用同池其他换盘的进度。
func (t topology) evidence(q Replacement, target string, resolve func(string) string) (string, string) {
	s := scan(t.pool)
	if target == "" || q.PoolID != t.pool.GUID || q.Pool != t.pool.Name || !simpleData(t.pool) || s.Revision == "" || s.Kind != "RESILVER" || s.Started <= 0 {
		return "", ""
	}
	pos := q.Position
	oldCount := 0
	matches := 0
	devices := map[string]bool{}
	guids := map[string]bool{}
	ids := map[string]bool{}
	peers := map[string]string{}
	raidz := t.nodes["data.0.0"].Kind == "raidz"
	if raidz {
		peers["data.0.0"] = t.nodes["data.0.0"].VdevGUID
	}
	for key, n := range t.nodes {
		if !guid(n.VdevGUID) || guids[n.VdevGUID] {
			return "", ""
		}
		guids[n.VdevGUID] = true
		if n.VdevGUID == q.Member {
			oldCount++
		}
		if n.Kind != "disk" {
			continue
		}
		if !wholeMember(n) || ids[n.ID] {
			return "", ""
		}
		ids[n.ID] = true
		name := resolve(n.ID)
		if name != resolve(n.Name+"-part1") {
			return "", ""
		}
		if name == "" {
			if n.VdevGUID != q.Member || s.State != "SCANNING" {
				return "", ""
			}
		} else {
			if devices[name] {
				return "", ""
			}
			devices[name] = true
		}
		if name == target {
			matches++
		}
		if key != q.Position && !strings.HasPrefix(key, q.Position+".") {
			peers[key] = n.VdevGUID + "/" + n.ID
			if raidz && !healthyPeer(n) {
				return "", ""
			}
		}
	}
	if matches != 1 {
		return "", ""
	}
	state := "unknown"
	switch s.State {
	case "SCANNING":
		if oldCount != 1 || t.nodes[pos].Kind != "replacing" || t.nodes[pos+".0"].VdevGUID != q.Member || t.nodes[pos+".0"].Kind != "disk" {
			return "", ""
		}
		final := topology{pool: t.pool, nodes: maps.Clone(t.nodes)}
		final.nodes[pos] = t.nodes[pos+".1"]
		delete(final.nodes, pos+".0")
		delete(final.nodes, pos+".1")
		if !final.supported() {
			return "", ""
		}
		pos += ".1"
		state = "running"
	case "FINISHED":
		if oldCount != 0 || !t.supported() {
			return "", ""
		}
		if s.Ended >= s.Started && s.Errors != nil && *s.Errors == 0 && t.pool.State == "ONLINE" {
			state = "complete"
		}
	default:
		return "", ""
	}
	n := t.nodes[pos]
	if n.Kind != "disk" || n.State != "ONLINE" || n.Vdevs != nil || resolve(n.ID) != target || n.VdevGUID == q.Member {
		return "", ""
	}
	if raidz && state == "complete" && (!healthyPeer(n) || t.nodes["data.0"].State != "ONLINE" || t.nodes["data.0.0"].State != "ONLINE") {
		return "", ""
	}
	return fmt.Sprintf("%d/%s/%s", s.Started, n.VdevGUID, fingerprint([]any{q.PoolID, q.Position, q.Member, q.Target, n.ID, peers})), state
}

func (t topology) observe(ctx context.Context, q Replacement) (string, string) {
	inv, e := disks.New("native")(ctx, true)
	if e != nil || inv.Partial {
		return "", ""
	}
	target := ""
	for _, d := range inv.Items {
		if d.Fingerprint != q.Target {
			continue
		}
		if d.Identity != "known" || d.State != "online" || target != "" {
			return "", ""
		}
		target = d.Name
	}
	return t.evidence(q, target, resolver(ctx, disks.New("native"), os.Readlink))
}

func ReplacementStatus(ctx context.Context, q Replacement, proof string) ReplacementReport {
	r := ReplacementReport{Code: "unknown", Position: q.Position, Member: q.Member, Target: q.Target, PoolID: q.PoolID}
	t, e := readTopology(ctx, q.Pool)
	if e != nil || t.pool.GUID != q.PoolID {
		return r
	}
	r.Health = state(t.pool.State)
	if proof != "" {
		current, code := t.observe(ctx, q)
		r.Code = verifiedReplacement(proof, current, code)
	}
	return r
}

func verifiedReplacement(proof, current, code string) string {
	if proof == "" || proof != current {
		return "unknown"
	}
	return code
}
