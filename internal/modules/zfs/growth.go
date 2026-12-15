package zfs

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"qishu/internal/modules/disks"
	"slices"
	"strconv"
	"strings"
)

// RAIDZ 重排与普通扫描相互独立。扩宽完成后可能自动启动巡检。
func reflow(p record) *Scan {
	s := &Scan{Kind: "RAIDZ", State: "UNKNOWN"}
	var a struct {
		State   string
		Index   *uint64 `json:"expanding_vdev,string"`
		Start   int64   `json:"start_time,string"`
		End     int64   `json:"end_time,string"`
		Done    *uint64 `json:"reflowed,string"`
		Total   *uint64 `json:"to_reflow,string"`
		Waiting string  `json:"waiting_for_resilver"`
	}
	if p.Expansion == nil {
		s.State = "NONE"
		s.Revision = fingerprint(nil)
		return s
	}
	if json.Unmarshal(p.Expansion, &a) != nil || a.Index == nil || a.Start <= 0 || a.Waiting != "0" && a.Waiting != "1" {
		return s
	}
	// 完成标志必须有对应的结束时间和计数，等待重建不能同时表示完成。
	if a.State != "SCANNING" && a.Waiting != "0" || a.State == "FINISHED" && (a.End < a.Start || a.Done == nil || a.Total == nil) {
		return s
	}
	switch a.State {
	case "SCANNING", "CANCELED", "FINISHED":
		s.State = a.State
	default:
		return s
	}
	if a.Waiting == "1" && a.State == "SCANNING" {
		s.State = "PAUSED"
	}
	s.reflowIndex = strconv.FormatUint(*a.Index, 10)
	s.Started, s.Ended, s.Examined, s.Total = a.Start, a.End, a.Done, a.Total
	// OpenZFS 的 to_reflow 取自当前已分配空间，完成后仍随业务写入变化，
	// 不能用它判定完成比例，也不能让它使已完成重排的票据失效。
	if a.State == "FINISHED" {
		a.Total = nil
	}
	s.Revision = fingerprint(a)
	return s
}

func growthProperty(ctx context.Context, q PoolCreation) (string, string) {
	var key, code string
	switch q.Mode {
	case "replace":
		key, code = "autoexpand", "autoexpand"
	case "widen":
		key, code = "feature@raidz_expansion", "feature"
		// 池可导入并不证明当前加载的内核模块能执行扩宽。
		info, err := os.Stat("/sys/module/zfs/features.pool/org.openzfs:raidz_expansion")
		if err != nil || !info.IsDir() {
			return "", code
		}
	default:
		return "", ""
	}
	v, e := deleteCommand(ctx, poolTool, "", "get", "-Hp", "-o", "value", key, q.Name)
	if e != nil || q.Mode == "replace" && v != "on" || q.Mode == "widen" && v != "enabled" && v != "active" {
		return "", code
	}
	return v, ""
}

// 以原整盘字节数判断换大盘，不能用 VDEV 已分配空间代替。
func largerDisk(ctx context.Context, t topology, leaf string, size uint64) bool {
	inv, e := disks.New("native")(ctx, true)
	if e != nil || inv.Partial {
		return false
	}
	resolve := resolver(ctx, func(context.Context, bool) (disks.Inventory, error) { return inv, nil }, os.Readlink)
	for _, n := range t.nodes {
		if n.Kind != "disk" || n.VdevGUID != leaf {
			continue
		}
		name := resolve(n.ID)
		if name == "" {
			return false
		}
		for _, d := range inv.Items {
			if d.Name == name && d.Capacity != nil {
				return *d.Capacity > 0 && size > *d.Capacity
			}
		}
	}
	return false
}

func (q PoolCreation) growthPlan(r *CreationReport, path string) []string {
	next := slices.Clone(r.Layout)
	for i := range next {
		g := &next[i]
		j := slices.Index(g.Leaves, q.Vdev)
		op := "replace"
		extra := ""
		if q.Mode == "widen" {
			if g.ID != q.Vdev || !strings.HasPrefix(g.Kind, "raidz") {
				continue
			}
			op = "attach"
			extra = "widen"
			g.Members = append(slices.Clone(g.Members), filepath.Base(path))
		} else {
			if j < 0 {
				continue
			}
			extra = strconv.Itoa(j) + "." + q.Vdev
			g.Members = slices.Clone(g.Members)
			g.Members[j] = filepath.Base(path)
			g.Leaves = slices.Clone(g.Leaves)
			g.Leaves[j] = ""
			if g.Kind == "single" {
				g.ID = ""
			}
		}
		r.Tolerance = minimum[g.Kind] - 1
		if g.Kind == "mirror" {
			r.Tolerance = len(g.Members) - 1
		}
		r.Check = strings.Join([]string{fingerprint(next), strconv.Itoa(i), strconv.FormatUint(r.Size, 10), fingerprint(r.Progress.Started), extra}, ".")
		return []string{op, q.Name, q.Vdev, path}
	}
	return nil
}

// 重排统计使用原生顶层编号。只在编号与布局序号一致时允许扩宽，
// 新盘须满足组内每个叶子的替换容量要求。
func expansionRequired(t topology, target string, widen bool) uint64 {
	for pos, n := range t.nodes {
		if n.VdevGUID != target {
			continue
		}
		if !widen {
			if n.Required == nil {
				return 0
			}
			return *n.Required
		}
		_, index, _ := strings.Cut(n.Name, "-")
		if pos != "data.0."+index {
			return 0
		}
		var required uint64
		for _, leaf := range children(n.Vdevs) {
			if leaf.Required == nil || *leaf.Required == 0 {
				return 0
			}
			required = max(required, *leaf.Required)
		}
		return required
	}
	return 0
}
