package zfs

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

func parseSnapshotDelete(v restoreView, rows map[string][]string, binding string, ids map[string]string, original []RestoreImpact) (restoreView, error) {
	ds, snap, _ := strings.Cut(v.Source, "@")
	root, _, _ := strings.Cut(ds, "/")
	r := rows[root]
	if r == nil || r[1] != "filesystem" {
		return v, invalid
	}
	v.rootID, v.rootTx = r[2], r[3]
	v.Identity = fingerprint([]any{binding, v.rootID, v.rootTx})
	names := append([]string{v.Source}, v.Additional...)
	if v.Recursive {
		// 删除源后仍按预览时的事务核对，不能改用同名重建对象的事务。
		known := map[string]bool{}
		for _, item := range original {
			known[item.Name] = true
		}
		var tx string
		if len(original) > 0 {
			tx = strconv.FormatUint(original[0].Tx, 10)
		} else if a := rows[v.Source]; a != nil {
			tx = a[3]
		}
		for name, a := range rows {
			child, short, _ := strings.Cut(name, "@")
			if strings.HasPrefix(child, ds+"/") && short == snap && (a[3] == tx || known[name]) {
				names = append(names, name)
			}
		}
		slices.Sort(names[1:])
	}
	// 每次写后核对池内未选择的对象身份，不把空间用量等动态属性算成变更。
	selected := make(map[string]bool, len(names))
	for _, name := range names {
		selected[name] = true
	}
	var unchanged [][]string
	for _, name := range slices.Sorted(maps.Keys(rows)) {
		if !selected[name] {
			unchanged = append(unchanged, rows[name][:4])
		}
	}
	v.untouched = fingerprint(unchanged)
	for _, name := range names {
		a := rows[name]
		if a == nil {
			continue
		}
		parent, _, _ := strings.Cut(name, "@")
		d := rows[parent]
		if d == nil || d[1] != "filesystem" && d[1] != "volume" || a[1] != "snapshot" || !datasetName.MatchString(parent) || len(name) > 255 {
			return v, invalid
		}
		tx, _ := strconv.ParseUint(a[3], 10, 64)
		item := RestoreImpact{
			Name: name, ID: a[2], Tx: tx, DatasetID: d[2], DatasetTx: d[3],
			Holds: a[6], Clones: a[8], Deferred: a[7] != "off",
			Replica: ids[name] != "" || ids[a[2]] != "",
			Unsafe:  d[12] != "-" || d[13] != "off",
		}
		v.blocked = v.blocked || item.Unsafe || item.Holds != "0" || item.Clones != "-" || item.Deferred || item.Replica
		v.Items = append(v.Items, item)
	}
	return v, nil
}

func reviewSnapshotDelete(plan RestorePlan, v restoreView) RestoreResult {
	current := map[string]RestoreImpact{}
	for _, i := range v.Items {
		current[i.Name] = i
	}
	plan.Version = ""
	plan.Items = slices.Clone(plan.Items)
	for n, i := range plan.Items {
		now, ok := current[i.Name]
		switch {
		case plan.Identity != v.Identity:
			plan.Items[n].State = "unknown"
		case !ok:
			plan.Items[n].State = "missing"
		case i.ID != now.ID || i.Tx != now.Tx || i.DatasetID != now.DatasetID || i.DatasetTx != now.DatasetTx:
			plan.Items[n].State = "replaced"
		default:
			plan.Items[n] = now
			plan.Items[n].State = "present"
		}
	}
	return RestoreResult{RestorePlan: plan, Code: "unknown"}
}

func applySnapshotDelete(v restoreView, read func() (restoreView, error), run func(...string) error) RestoreResult {
	out := RestoreResult{RestorePlan: v.RestorePlan, Code: "unknown"}
	out.Items = slices.Clone(v.Items)
	for i := range out.Items {
		out.Items[i].State = "skipped"
	}
	for n := len(v.Items) - 1; n >= 0; n-- {
		victim := v.Items[n]
		ds, _, _ := strings.Cut(victim.Name, "@")
		root, _, _ := strings.Cut(ds, "/")
		out.Items[n].State = "unknown"
		// 空保留名仅用于手动删除。与回滚共用同一事务内的身份和依赖检查。
		if run("program", "--", root, "-", root, signedRestoreID(v.rootID), ds, signedRestoreID(victim.DatasetID), victim.Name, signedRestoreID(victim.ID), "", "", strconv.FormatUint(victim.Tx, 10), "", v.rootTx, victim.DatasetTx) != nil {
			return out
		}
		next, e := read()
		if e != nil || next.Identity != v.Identity || next.Pool != v.Pool || next.untouched != v.untouched {
			return out
		}
		if !slices.ContainsFunc(next.Items, func(i RestoreImpact) bool { return i.Name == victim.Name }) {
			out.Items[n].State = "deleted"
		}
		if next.blocked || !slices.Equal(next.Items, v.Items[:n]) {
			return out
		}
	}
	out.Code = "ok"
	return out
}
