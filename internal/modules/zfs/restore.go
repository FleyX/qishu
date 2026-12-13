package zfs

import (
	"context"
	_ "embed"
	"encoding/json/v2"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

type RestoreSpec struct {
	Additional []string `json:"additional,omitempty"`
	Recursive  bool     `json:"recursive,omitempty"`
	Action     string   `json:"action"`
	Source     string   `json:"source"`
	Target     string   `json:"target"`
}
type RestoreImpact struct {
	DatasetID string `json:"datasetId,omitempty"`
	DatasetTx string `json:"datasetTx,omitempty"`
	Unsafe    bool   `json:"unsafe,omitempty"`
	Name      string `json:"name"`
	ID        string `json:"id"`
	Tx        uint64 `json:"tx"`
	Holds     string `json:"holds"`
	Clones    string `json:"clones"`
	Replica   bool   `json:"replica"`
	Deferred  bool   `json:"deferred"`
	State     string `json:"state,omitempty"`
}
type RestorePlan struct {
	RestoreSpec
	Pool     string          `json:"pool"`
	Identity string          `json:"identity"`
	Written  string          `json:"written"`
	Items    []RestoreImpact `json:"items"`
	Version  string          `json:"version"`
}
type RestoreFrame struct {
	RestorePlan
	Owner       string `json:"owner"`
	ConfirmName string `json:"confirmName"`
	Confirmed   bool   `json:"confirmed"`
	Review      bool   `json:"review"`
	Wake        string `json:"wake"`
}
type RestoreResult struct {
	RestorePlan
	Code string `json:"code"`
	Wake string `json:"wake,omitempty"`
}

func (f RestoreFrame) Valid() bool {
	ds, snap, _ := strings.Cut(f.Source, "@")
	src := SnapshotFrame{Owner: f.Owner, SnapshotPlan: SnapshotPlan{SnapshotSpec: SnapshotSpec{Dataset: ds, Name: snap}}}
	pool, _, _ := strings.Cut(ds, "/")
	if !src.Valid() || f.Wake != "" && (f.Confirmed || !version.MatchString(f.Wake)) {
		return false
	}
	if f.Action != "delete" && (f.Recursive || len(f.Additional) != 0) {
		return false
	}
	switch f.Action {
	case "delete":
		if f.Target != "" || len(f.Additional) >= 128 || f.Recursive && len(f.Additional) > 0 || f.Confirmed && f.ConfirmName != f.Source || !f.Confirmed && f.ConfirmName != "" {
			return false
		}
		seen := map[string]bool{f.Source: true}
		for _, name := range f.Additional {
			src.Dataset, src.Name, _ = strings.Cut(name, "@")
			p, _, _ := strings.Cut(src.Dataset, "/")
			if seen[name] || p != pool || !src.Valid() {
				return false
			}
			seen[name] = true
		}
	case "clone":
		if !(DeleteRequest{Name: f.Target}).Valid() || !strings.HasPrefix(f.Target, pool+"/") || f.ConfirmName != "" {
			return false
		}
	case "rollback":
		if !strings.Contains(ds, "/") || f.Target != "" || f.Confirmed && f.ConfirmName != f.Source || !f.Confirmed && f.ConfirmName != "" {
			return false
		}
	default:
		return false
	}
	if !f.Confirmed && !f.Review {
		return f.Version == "" && f.Identity == "" && f.Pool == "" && len(f.Items) == 0 && f.Written == ""
	}
	return f.Confirmed != f.Review && version.MatchString(f.Version) && version.MatchString(f.Identity) && guid(f.Pool) && len(f.Items) > 0 && f.Items[0].Name == f.Source
}

// RetentionBody 与独立任务共享完整校验规则，保持已有任务正文逐字节不变。
//
//go:embed retention.py
var RetentionBody string

const protectionReader = `
import os, stat, re, json
def number(value):
    check(re.fullmatch('[1-9][0-9]{0,19}', value) and int(value) < 2**64)
    return value
print(json.dumps(protections(3)))
`

func replicaGuard(write bool) (*os.File, error) {
	const root = "/var/lib/qishu-replication"
	if write {
		if err := os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
			return nil, invalid
		}
	}
	dir, e := os.OpenFile(root, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if !write && os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, invalid
	}
	st, e := dir.Stat()
	if e != nil || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Mode() != os.ModeDir|0700 || syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		dir.Close()
		return nil, invalid
	}
	return dir, nil
}

func replicaIDs(ctx context.Context, dir *os.File) (map[string]string, error) {
	if dir == nil {
		return nil, nil
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-")
	cmd.Env = []string{"LC_ALL=C"}
	cmd.ExtraFiles = []*os.File{dir}
	cmd.Stdin = strings.NewReader(RetentionBody + protectionReader)
	var out limitedOutput
	cmd.Stdout = &out
	var ids map[string]string
	if cmd.Run() != nil || json.Unmarshal(out.buf.Bytes(), &ids) != nil || ids == nil {
		return nil, invalid
	}
	return ids, nil
}

func (g *SnapshotGrants) Restore(ctx context.Context, f RestoreFrame) RestoreResult {
	if !f.Valid() {
		return RestoreResult{Code: "invalid"}
	}
	ds, snap, _ := strings.Cut(f.Source, "@")
	pool, _, _ := strings.Cut(ds, "/")
	p, err := snapshotPool(ctx, pool)
	if err != nil {
		return RestoreResult{Code: "unavailable"}
	}
	safe := safePool(p, os.ReadFile)
	var dir *os.File
	var protected map[string]string
	defer func() {
		if dir != nil {
			dir.Close()
		}
	}()

	return g.restore(f, p.guid, safe, func() (restoreView, error) {
		if dir == nil && f.Action != "clone" {
			dir, err = replicaGuard(f.Confirmed)
			if err != nil {
				return restoreView{}, invalid
			}
		}
		binding, id, e := guardedPool(ctx, pool, !safe)
		if e != nil || id != p.guid {
			return restoreView{}, invalid
		}
		raw, e := deleteCommand(ctx, zfsTool, "", "list", "-Hpr", "-t", "all", "-o", "name,type,guid,createtxg,mounted,volmode,userrefs,defer_destroy,clones,origin,sharenfs,sharesmb,receive_resume_token,encryption,org.qishu:restore,readonly,canmount,mountpoint,exec,devices,setuid", pool)
		if e != nil {
			return restoreView{}, invalid
		}
		written := ""
		if f.Action == "rollback" {
			written, e = deleteCommand(ctx, zfsTool, "", "get", "-Hp", "-o", "value", "written@"+snap, ds)
			if e != nil || !deleteNumber(written) {
				return restoreView{}, invalid
			}
			if _, e = os.Lstat("/dev/zvol/" + ds); !os.IsNotExist(e) {
				return restoreView{}, invalid
			}
		}
		again, _, e := guardedPool(ctx, pool, !safe)
		if e != nil || again != binding {
			return restoreView{}, invalid
		}
		ids, e := replicaIDs(ctx, dir)
		if e != nil || protected != nil && !maps.Equal(protected, ids) {
			return restoreView{}, invalid
		}
		protected = ids
		return parseRestore(f.RestoreSpec, id, binding, raw, written, ids, f.Items...)
	}, func(args ...string) error {
		if args[0] == "program" {
			_, e := deleteCommand(ctx, zfsTool, restoreDestroy, args...)
			return e
		}
		_, e := invoke(ctx, zfsTool, args...)
		return e
	})
}

type restoreView struct {
	RestorePlan
	blocked, exists, matched, volume             bool
	untouched                                    string
	marker, rootID, datasetID, rootTx, datasetTx string
}

func parseRestore(q RestoreSpec, pool, binding, raw, written string, ids map[string]string, original ...RestoreImpact) (restoreView, error) {
	v := restoreView{RestorePlan: RestorePlan{RestoreSpec: q, Pool: pool, Written: written}}
	ds, _, _ := strings.Cut(q.Source, "@")
	rows := map[string][]string{}
	for line := range strings.SplitSeq(raw, "\n") {
		a := strings.Split(line, "\t")
		if len(a) != 21 || rows[a[0]] != nil || !guid(a[2]) || !guid(a[3]) {
			return v, invalid
		}
		rows[a[0]] = a
	}
	if q.Action == "delete" {
		return parseSnapshotDelete(v, rows, binding, ids, original)
	}
	d, s := rows[ds], rows[q.Source]
	if d == nil || s == nil || s[1] != "snapshot" || d[1] != "filesystem" && d[1] != "volume" {
		return v, invalid
	}
	v.volume = d[1] == "volume"
	v.blocked = d[12] != "-" || d[13] != "off" || s[7] != "off"
	if q.Action == "clone" {
		parent := rows[q.Target[:strings.LastIndexByte(q.Target, '/')]]
		if parent == nil || parent[1] != "filesystem" {
			return v, invalid
		}
		v.Identity = fingerprint([]any{binding, d, parent, s[2], s[3]})
		v.Items = []RestoreImpact{{Name: q.Source, ID: s[2]}}
		v.blocked = v.blocked || parent[12] != "-" || parent[13] != "off"
		if t := rows[q.Target]; t != nil {
			v.exists = true
			v.marker = t[14]
			v.matched = t[1] == d[1] && t[2] != d[2] && t[2] != parent[2] && t[9] == q.Source && t[15] == "on" && (t[1] == "filesystem" && t[16] == "noauto" && t[17] == "legacy" && t[18] == "off" && t[19] == "off" && t[20] == "off" && t[4] == "no" && t[10] == "off" && t[11] == "off" || t[1] == "volume" && t[5] == "none")
		}
		return v, nil
	}
	root, _, _ := strings.Cut(ds, "/")
	if rows[root] == nil || rows[root][1] != "filesystem" {
		return v, invalid
	}
	v.rootID, v.datasetID = rows[root][2], d[2]
	v.rootTx, v.datasetTx = rows[root][3], d[3]
	v.Identity = fingerprint([]any{binding, d, v.rootID, v.rootTx})
	v.blocked = v.blocked || d[15] != "off" || d[9] != "-" || d[1] == "filesystem" && (d[4] != "no" || d[10] != "off" || d[11] != "off") || d[1] == "volume" && d[5] != "none"
	start, _ := strconv.ParseUint(s[3], 10, 64)
	for name, a := range rows {
		if !strings.HasPrefix(name, ds+"@") && !strings.HasPrefix(name, ds+"#") {
			continue
		}
		tx, _ := strconv.ParseUint(a[3], 10, 64)
		if tx < start {
			continue
		}
		if a[1] != "snapshot" || !snapshotShort.MatchString(strings.TrimPrefix(name, ds+"@")) || !deleteNumber(a[6]) || a[8] == "" || tx == start && name != q.Source {
			v.blocked = true
		}
		item := RestoreImpact{Name: name, ID: a[2], Tx: tx, Holds: a[6], Clones: a[8], Replica: ids[a[2]] != "" || ids[name] != "", Deferred: a[7] != "off"}
		if name != q.Source && (item.Holds != "0" || item.Clones != "-" || item.Replica || item.Deferred) {
			v.blocked = true
		}
		v.Items = append(v.Items, item)
	}
	slices.SortFunc(v.Items, func(a, b RestoreImpact) int { return strings.Compare(a.Name, b.Name) })
	slices.SortStableFunc(v.Items, func(a, b RestoreImpact) int {
		if a.Tx < b.Tx {
			return -1
		}
		if a.Tx > b.Tx {
			return 1
		}
		return 0
	})
	return v, nil
}

func (g *SnapshotGrants) restore(f RestoreFrame, pool string, safe bool, read func() (restoreView, error), run func(...string) error) RestoreResult {
	fail := func(code string) RestoreResult { return RestoreResult{Code: code} }
	if !f.Valid() {
		return fail("invalid")
	}
	expected := f.RestorePlan
	expected.Version = ""
	bind := func(plan RestorePlan) string { return fingerprint([]any{"restore", f.Owner, plan, safe}) }
	if f.Confirmed {
		if !g.consume(f.Version, bind(expected)) {
			return fail("expired")
		}
	} else {
		key := f.Wake
		f.Wake = ""
		b := fingerprint([]any{"restoreWake", pool, f})
		if key != "" {
			if !g.consume(key, b) {
				return fail("expired")
			}
		} else if !safe {
			ticket := g.issue(b)
			if ticket == "" {
				return fail("unavailable")
			}
			return RestoreResult{Code: "wake", Wake: ticket}
		}
	}
	if f.Pool != "" && pool != f.Pool {
		return fail("changed")
	}
	v, e := read()
	if e != nil {
		return fail("unavailable")
	}
	if b, e := json.Marshal(v.RestorePlan); e != nil || len(b) > 96<<10 {
		return fail("limit")
	}
	clone := f.Action == "clone"
	if f.Review && f.Action == "delete" {
		return reviewSnapshotDelete(f.RestorePlan, v)
	}
	if f.Review {
		if v.Identity != f.Identity || v.Items[0].ID != f.Items[0].ID || v.Items[0].Tx != f.Items[0].Tx {
			return fail("changed")
		}
		// 当前状态不能证明原地回滚发生过，尤其是原本没有写入时。
		code := "unknown"
		if !clone {
			f.Items = slices.Clone(f.Items)
			current := map[string]RestoreImpact{}
			for _, item := range v.Items {
				current[item.Name] = item
			}
			for i, old := range f.Items {
				now, found := current[old.Name]
				switch {
				case !found:
					f.Items[i].State = "missing"
				case now.ID != old.ID || now.Tx != old.Tx:
					f.Items[i].State = "replaced"
				default:
					f.Items[i] = now
					f.Items[i].State = "present"
				}
				delete(current, old.Name)
			}
			for _, item := range v.Items {
				if _, found := current[item.Name]; found {
					item.State = "extra"
					f.Items = append(f.Items, item)
				}
			}
			v.Items = f.Items
			if b, e := json.Marshal(v.RestorePlan); e != nil || len(b) > 192<<10 {
				return fail("limit")
			}
		}
		if clone && v.matched && v.marker == fingerprint(f.Version) {
			code = "matched"
		}
		return RestoreResult{RestorePlan: v.RestorePlan, Code: code}
	}
	if f.Action == "delete" && !f.Confirmed && len(v.Items) < 1+len(f.Additional) {
		return fail("changed")
	}
	if v.exists {
		return fail("conflict")
	}
	if v.blocked {
		return RestoreResult{RestorePlan: v.RestorePlan, Code: "blocked"}
	}
	if !f.Confirmed {
		v.Version = g.issue(bind(v.RestorePlan))
		if v.Version == "" {
			return fail("unavailable")
		}
		return RestoreResult{RestorePlan: v.RestorePlan, Code: "preview"}
	}
	if bind(v.RestorePlan) != bind(expected) {
		return fail("changed")
	}
	if f.Action == "delete" {
		return applySnapshotDelete(v, read, run)
	}
	if clone {
		args := []string{"clone", "-o", "org.qishu:restore=" + fingerprint(f.Version), "-o", "readonly=on"}
		if v.volume {
			args = append(args, "-o", "volmode=none")
		} else {
			args = append(args, "-o", "canmount=noauto", "-o", "mountpoint=legacy", "-o", "exec=off", "-o", "setuid=off", "-o", "devices=off", "-o", "sharenfs=off", "-o", "sharesmb=off")
		}
		if run(append(args, f.Source, f.Target)...) != nil {
			return fail("unknown")
		}
		after, e := read()
		if e != nil || after.Identity != v.Identity || !after.matched || after.marker != fingerprint(f.Version) {
			return fail("unknown")
		}
	} else {
		// 禁止 -r/-R 吞入并发创建的对象。每一步仅销毁已确认的单个快照。
		for len(expected.Items) > 1 {
			n := len(expected.Items) - 1
			ds, _, _ := strings.Cut(f.Source, "@")
			root, _, _ := strings.Cut(ds, "/")
			victim, keep := expected.Items[n], expected.Items[0]
			if run("program", "--", root, "-", root, signedRestoreID(v.rootID), ds, signedRestoreID(v.datasetID), victim.Name, signedRestoreID(victim.ID), keep.Name, signedRestoreID(keep.ID), strconv.FormatUint(victim.Tx, 10), strconv.FormatUint(keep.Tx, 10), v.rootTx, v.datasetTx) != nil {
				return fail("unknown")
			}
			expected.Items = expected.Items[:n]
			next, e := read()
			if e != nil || next.blocked || bind(next.RestorePlan) != bind(expected) {
				return fail("unknown")
			}
		}
		// 原生回滚仅按名执行，最后一次读取后仍须排除外部并发管理。
		last, e := read()
		if e != nil || last.blocked || bind(last.RestorePlan) != bind(expected) || run("rollback", f.Source) != nil {
			return fail("unknown")
		}
		after, e := read()
		expected.Written = "0"
		if e != nil || after.blocked || bind(after.RestorePlan) != bind(expected) {
			return fail("unknown")
		}
	}
	return RestoreResult{Code: "ok"}
}

const restoreDestroy = `
local a = (...).argv
for i=1,5,2 do assert(tostring(zfs.get_prop(a[i],"guid"))==a[i+1]) end
assert(tostring(zfs.get_prop(a[1],"createtxg"))==a[11])
assert(tostring(zfs.get_prop(a[3],"createtxg"))==a[12])
assert(tostring(zfs.get_prop(a[5],"createtxg"))==a[9])
if a[7]~="" then
assert(a[5]~=a[7])
assert(tostring(zfs.get_prop(a[7],"guid"))==a[8])
assert(tostring(zfs.get_prop(a[7],"createtxg"))==a[10])
assert(zfs.get_prop(a[7],"defer_destroy")=="off")
end
assert(zfs.get_prop(a[5],"userrefs")==0)
assert(zfs.get_prop(a[5],"defer_destroy")=="off")
for c in zfs.list.clones(a[5]) do error("clone") end
assert(zfs.sync.destroy(a[5])==0)
`

func signedRestoreID(id string) string {
	n, _ := strconv.ParseUint(id, 10, 64)
	return strconv.FormatInt(int64(n), 10)
}
