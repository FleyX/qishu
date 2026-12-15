package zfs

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"

	"qishu/internal/modules/disks"
)

// OpenZFS 2.3 的 status -j 不直接返回 whole_disk。仅整盘模式下，
// 不带 -P 的名称才会去除原始 path 中的分区后缀。要求两者在同一记录中可交叉核实。
func wholeMember(n record) bool {
	if n.Whole != nil && string(n.Whole) != "1" && string(n.Whole) != `"1"` {
		return false
	}
	if !byID.MatchString(n.ID) || !strings.HasSuffix(n.ID, "-part1") {
		return false
	}
	return byID.MatchString(n.Name) && n.Path == "/dev/disk/by-id/"+n.Name+"-part1"
}

func (t topology) supported() bool {
	root, ok := t.nodes["data.0"]
	if !ok || root.Name != t.pool.Name || root.Kind != "root" || root.VdevGUID != t.pool.GUID || root.Vdevs == nil {
		return false
	}
	seen := map[string]bool{}
	ids := map[string]bool{}
	paths := map[string]bool{}
	children := map[string]int{}
	for pos, n := range t.nodes {
		if !guid(n.VdevGUID) || seen[n.VdevGUID] || n.Class != "normal" {
			return false
		}
		seen[n.VdevGUID] = true
		if pos == "data.0" {
			continue
		}
		if !dataPosition.MatchString(pos) {
			return false
		}
		parent := pos[:strings.LastIndex(pos, ".")]
		if parent != "data.0" && t.nodes[parent].Kind != "mirror" && t.nodes[parent].Kind != "raidz" {
			return false
		}
		children[parent]++
		switch n.Kind {
		case "raidz":
			// status 的 raidz 类型不区分校验级别。仅允许唯一顶层三盘 RAIDZ1。
			if pos != "data.0.0" || n.Name != "raidz1-0" || n.Vdevs == nil || len(t.nodes) != 5 {
				return false
			}
		case "mirror":
			if parent != "data.0" || n.Vdevs == nil {
				return false
			}
		case "disk":
			if !wholeMember(n) || n.Vdevs != nil || ids[n.ID] || paths[n.Path] {
				return false
			}
			ids[n.ID] = true
			paths[n.Path] = true
		default:
			return false
		}
	}
	for pos, n := range t.nodes {
		if n.Kind == "root" && children[pos] == 0 || n.Kind == "mirror" && children[pos] < 2 || n.Kind == "raidz" && children[pos] != 3 {
			return false
		}
		for i := 0; i < children[pos]; i++ {
			if _, ok := t.nodes[pos+"."+strconv.Itoa(i)]; !ok {
				return false
			}
		}
	}
	return true
}

// 不能从空签名推断目标没有归属。其他池的离线成员、缓存或备用盘
// 无法解析到当前设备时同样不能排除冲突。
func noOtherOwner(raw []byte, t topology, target string, resolve func(string) string) bool {
	var doc struct{ Pools json.RawMessage }
	if json.Unmarshal(raw, &doc) != nil {
		return false
	}
	found := t.pool.Name == ""
	var visit func(json.RawMessage, int) error
	visit = func(nodes json.RawMessage, depth int) error {
		if depth > 16 {
			return invalid
		}
		count := 0
		err := each(nodes, func(_ int, n record) error {
			count++
			switch n.Kind {
			case "root", "mirror", "raidz", "draid", "replacing", "spare":
				return visit(n.Vdevs, depth+1)
			case "disk":
				if n.Vdevs != nil || !byID.MatchString(n.ID) {
					return invalid
				}
				name := resolve(n.ID)
				path, ok := strings.CutPrefix(n.Path, "/dev/disk/by-id/")
				if !ok || !byID.MatchString(path) || name == "" || name == target || resolve(path) != name {
					return invalid
				}
				return nil
			}
			return invalid
		})
		if count == 0 {
			return invalid
		}
		return err
	}
	err := each(doc.Pools, func(_ int, p record) error {
		if !guid(p.GUID) || p.Vdevs == nil {
			return invalid
		}
		if p.Name == t.pool.Name || p.GUID == t.pool.GUID {
			if found || p.Name != t.pool.Name || p.GUID != t.pool.GUID || scan(p).Revision != scan(t.pool).Revision || !simpleData(p) {
				return invalid
			}
			found = true
			return nil
		}
		for _, group := range []json.RawMessage{p.Vdevs, p.Logs, p.Special, p.Dedup, p.L2cache, p.Spares} {
			if group != nil && visit(group, 0) != nil {
				return invalid
			}
		}
		return nil
	})
	return err == nil && found
}

func simpleData(p record) bool {
	return p.Logs == nil && p.Special == nil && p.Dedup == nil && p.L2cache == nil && p.Spares == nil
}
func exclusiveTarget(ctx context.Context, t topology, target string) bool {
	raw, e := invoke(ctx, poolTool, "status", "-j", "-p", "-P")
	return e == nil && noOtherOwner(raw, t, target, resolver(ctx, disks.New("native"), os.Readlink))
}
