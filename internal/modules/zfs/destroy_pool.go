package zfs

import (
	"context"
	"os"
	"strings"
)

type DestroyScope struct {
	Size      string   `json:"size"`
	Allocated string   `json:"allocated"`
	Datasets  []string `json:"datasets"`
	Snapshots []string `json:"snapshots"`
}

// 书签、卷、克隆和保留中的快照不在可确认范围内。原始 GUID 一并绑定，不能只比较名称。
func destroyScope(pool, capacity, raw string) (*DestroyScope, string) {
	c := strings.Split(capacity, "\t")
	if len(c) != 2 || !guid(c[0]) || !deleteNumber(c[1]) {
		return nil, ""
	}
	s := &DestroyScope{Size: c[0], Allocated: c[1], Snapshots: []string{}}
	seen := map[string]bool{}
	ids := map[string]bool{}
	for line := range strings.SplitSeq(raw, "\n") {
		a := strings.Split(line, "\t")
		if len(a) != 7 || !inside(a[0], pool) || seen[a[0]] || !guid(a[2]) || ids[a[2]] || a[5] != "-" || a[6] != "-" {
			return nil, ""
		}
		seen[a[0]], ids[a[2]] = true, true
		switch a[1] {
		case "filesystem":
			if !datasetName.MatchString(a[0]) {
				return nil, ""
			}
			s.Datasets = append(s.Datasets, a[0])
		case "snapshot":
			parent, name, ok := strings.Cut(a[0], "@")
			if !ok || !datasetName.MatchString(parent) || !propertyValue.MatchString(name) || a[3] != "0" || a[4] != "off" {
				return nil, ""
			}
			s.Snapshots = append(s.Snapshots, a[0])
		default:
			return nil, ""
		}
	}
	if !seen[pool] {
		return nil, ""
	}
	for _, name := range s.Datasets {
		if name != pool && !seen[name[:strings.LastIndexByte(name, '/')]] {
			return nil, ""
		}
	}
	for _, name := range s.Snapshots {
		parent, _, _ := strings.Cut(name, "@")
		if !seen[parent] {
			return nil, ""
		}
	}
	return s, fingerprint([]string{capacity, raw})
}

// 任务脚本已移除也可能保留基线。接收侧或改名后的快照需要按 GUID 识别。
func destroyProtected(pool, raw string, ids map[string]string) bool {
	for key := range ids {
		if inside(key, pool) {
			return true
		}
	}
	for line := range strings.SplitSeq(raw, "\n") {
		a := strings.Split(line, "\t")
		if len(a) != 7 || ids[a[2]] != "" {
			return true
		}
	}
	return false
}

func destroyDependencies(ctx context.Context, p TransferPool, guard *os.File) (*DestroyScope, string, string) {
	if !p.Active || p.Readonly != "off" {
		return nil, "", "blocked"
	}
	capacity, e := deleteCommand(ctx, poolTool, "", "list", "-Hp", "-o", "size,allocated", p.Name)
	if e != nil {
		return nil, "", "blocked"
	}
	raw, e := deleteCommand(ctx, zfsTool, "", "list", "-Hpr", "-t", "all", "-o", "name,type,guid,userrefs,defer_destroy,clones,origin", p.Name)
	if e != nil {
		return nil, "", "blocked"
	}
	scope, rev := destroyScope(p.Name, capacity, raw)
	if scope == nil {
		return nil, "", "blocked"
	}
	ids, e := replicaIDs(ctx, guard)
	if e != nil {
		return nil, "", "blocked"
	}
	if destroyProtected(p.Name, raw, ids) {
		return nil, "", "tasks"
	}
	if ids == nil {
		ids = map[string]string{}
	}
	deps, code := transferDependencies(ctx, p)
	if code != "" {
		return nil, "", code
	}
	if deps == "" {
		return nil, "", "blocked"
	}
	return scope, fingerprint([]any{rev, deps, ids}), ""
}

// 池从活动清单消失也可能是导出。必须在每个原成员上读回销毁状态。
func destroyedLabel(raw, id, leaf string) bool {
	fields := map[string]string{}
	complete := false
	for line := range strings.SplitSeq(raw, "\n") {
		if !strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "     ") {
			continue
		}
		if strings.HasPrefix(line, "    labels = ") {
			if complete || strings.TrimSpace(line) != "labels = 0 1 2 3" {
				return false
			}
			complete = true
		}
		k, v, ok := strings.Cut(line[4:], ": ")
		if ok {
			if _, dup := fields[k]; dup {
				return false
			}
			fields[k] = v
		}
	}
	return complete && fields["state"] == "2" && fields["pool_guid"] == id && fields["guid"] == leaf
}

func destroyResult(ctx context.Context, q Transfer, pools []TransferPool, inv string, before transferProof, read func(string) (string, error)) TransferReport {
	unknown := TransferReport{Code: "unknown"}
	if inv == "" || len(before.leaves) == 0 || len(before.leaves) != len(before.members) {
		return unknown
	}
	for _, p := range pools {
		if p.Name == q.Name || p.ID == q.ID {
			return unknown
		}
	}
	for path, leaf := range before.leaves {
		raw, e := read(path)
		if e != nil || !destroyedLabel(raw, q.ID, leaf) {
			return unknown
		}
	}
	for _, same := range before.members {
		if !same() {
			return unknown
		}
	}
	if ctx.Err() != nil {
		return unknown
	}
	return TransferReport{Code: "complete", Pools: []TransferPool{{Name: q.Name, ID: q.ID, Members: before.paths}}}
}
