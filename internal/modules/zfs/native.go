package zfs

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"qishu/internal/modules/disks"
)

func invoke(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin"}
	var buf limitedOutput
	cmd.Stdout = &buf
	err := cmd.Run()
	return buf.buf.Bytes(), err
}

// revision 包含成员标识、实例、拓扑和系统保护证据，排除正常写入会改变的空间统计。
type poolBinding struct{ statusGUID, revision string }

func poolIdentity(ctx context.Context, pool string) (poolBinding, error) {
	inv, e := New("native")(ctx)
	if e != nil || !inv.Available {
		return poolBinding{}, invalid
	}
	for i, p := range inv.Items {
		if p.Name != pool {
			continue
		}
		for _, other := range inv.Items[i+1:] {
			if other.Name == pool {
				return poolBinding{}, invalid
			}
		}
		if p.State != "ONLINE" || !checkedPool(p, os.ReadFile, true) {
			return poolBinding{}, invalid
		}
		members := map[string]bool{}
		for _, n := range p.Nodes {
			if n.State != "ONLINE" {
				return poolBinding{}, invalid
			}
			if n.Disk != "" {
				members[n.Disk] = true
			}
		}
		ids, e := disks.PoolDevices(ctx, members)
		if e != nil {
			return poolBinding{}, e
		}
		raw, e := invoke(ctx, "/usr/sbin/zpool", "get", "-Hp", "-o", "property,value", "guid,bootfs,readonly,altroot", pool)
		if e != nil {
			return poolBinding{}, e
		}
		return bindPool(p, ids, len(inv.Items), raw)
	}
	return poolBinding{}, invalid
}

func bindPool(p Pool, ids string, count int, raw []byte) (poolBinding, error) {
	values := map[string]string{}
	for l := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		k, v, ok := strings.Cut(l, "\t")
		if _, duplicate := values[k]; !ok || duplicate {
			return poolBinding{}, invalid
		}
		values[k] = v
	}
	guid, e := strconv.ParseUint(values["guid"], 10, 64)
	if e != nil || guid == 0 || values["bootfs"] != "-" || values["readonly"] != "off" || values["altroot"] != "-" {
		return poolBinding{}, invalid
	}
	var statusGUID string
	if p.Scan != nil {
		statusGUID = p.Scan.GUID
	}
	if statusGUID != "" && statusGUID != values["guid"] {
		return poolBinding{}, invalid
	}
	return poolBinding{statusGUID: statusGUID, revision: fingerprint([]any{p.Name, guid, ids, p.Nodes, count})}, nil
}

const extra = ",guid,mounted,canmount,sharenfs,sharesmb,encryption,refreservation,refquota,filesystem_limit,filesystem_count,receive_resume_token"

func snapshot(ctx context.Context, pool string) (treeState, error) {
	var s treeState
	id, e := poolIdentity(ctx, pool)
	if e != nil {
		return s, e
	}
	raw, e := invoke(ctx, zfsTool, "get", "-j", "-p", "-t", "filesystem,volume", "-r", fields+extra, pool)
	if e != nil {
		return s, e
	}
	after, e := poolIdentity(ctx, pool)
	if e != nil || after != id {
		return s, invalid
	}
	return decodeState(raw, pool, id.revision)
}
func decodeState(raw []byte, pool, id string) (treeState, error) {
	s := treeState{Identity: id, Tree: map[string]resource{}}
	var list Datasets
	list.add(raw, pool, true)
	var doc struct {
		Datasets map[string]struct{ Properties map[string]nativeProperty }
	}
	if list.Partial || json.Unmarshal(raw, &doc) != nil {
		return s, invalid
	}
	seen := map[string]bool{}
	for _, d := range list.Items {
		props := doc.Datasets[d.Name].Properties
		get := func(k string) string { return props[k].Value }
		r := resource{
			GUID: get("guid"), Kind: d.Kind, Mounted: get("mounted"), Canmount: get("canmount"),
			ShareNFS: get("sharenfs"), ShareSMB: get("sharesmb"), Encryption: get("encryption"),
			Limit: get("filesystem_limit"), Count: get("filesystem_count"),
			RefReservation: get("refreservation"), RefQuota: get("refquota"),
			Used: *d.Used, Available: *d.Available, Props: map[string]Property{},
		}
		n, e := strconv.ParseUint(r.GUID, 10, 64)
		if e != nil || n == 0 || seen[r.GUID] {
			return s, invalid
		}
		seen[r.GUID] = true
		if get("receive_resume_token") != "-" {
			return s, invalid
		}
		if d.Kind == "filesystem" {
			if r.Limit != "none" {
				if _, e := strconv.ParseUint(r.Limit, 10, 63); e != nil {
					return s, invalid
				}
				if _, e := strconv.ParseUint(r.Count, 10, 63); e != nil {
					return s, invalid
				}
			}
			if r.Mounted != "yes" && r.Mounted != "no" || r.Canmount != "on" && r.Canmount != "off" && r.Canmount != "noauto" {
				return s, invalid
			}
			for _, k := range []string{"quota", "reservation", "refquota", "refreservation"} {
				if _, e := strconv.ParseUint(get(k), 10, 64); e != nil {
					return s, invalid
				}
			}
		}
		for _, p := range d.Properties {
			if p.Source == "unknown" || p.Source == "temporary" {
				return s, invalid
			}
			r.Props[p.Name] = p
		}
		s.Tree[d.Name] = r
	}
	return s, nil
}
func checkMounts(ctx context.Context, s treeState, r Report) string {
	// 不为排除跨池冲突而读取其他池的元数据。
	checked := false
	var ids []string
	paths := map[string]string{}
	for name, d := range s.Tree {
		paths[name] = d.Props["mountpoint"].Value
	}
	for _, i := range r.Changes {
		if i.After.Name == "mountpoint" {
			paths[i.Name] = i.After.Value
		}
	}
	for _, i := range r.Changes {
		if i.After.Name != "mountpoint" {
			continue
		}
		if i.Before != nil && i.Before.Value != "none" {
			id := disks.FreeMountIdentity(i.Before.Value)
			if id == "" {
				return ""
			}
			ids = append(ids, id)
		}
		p := i.After.Value
		if p == "none" {
			continue
		}
		if !checked {
			inv, e := New("native")(ctx)
			if e != nil || len(inv.Items) != 1 || !strings.HasPrefix(i.Name, inv.Items[0].Name+"/") {
				return ""
			}
			checked = true
		}
		id := disks.FreeMountIdentity(p)
		ids = append(ids, id)
		if id == "" {
			return ""
		}
		for name, other := range paths {
			if name == i.Name || other == "none" || other == "" {
				continue
			}
			if s.Tree[name].Canmount == "off" && s.Tree[name].Mounted == "no" && strings.HasPrefix(i.Name, name+"/") && strings.HasPrefix(p, other+"/") {
				continue
			}
			if other == "legacy" || other == p || strings.HasPrefix(other, p+"/") || strings.HasPrefix(p, other+"/") {
				return ""
			}
		}
	}
	return fingerprint(ids)
}

func Properties(ctx context.Context, q Change, owner string) Report {
	pool, _, _ := strings.Cut(q.Name, "/")
	return q.run(ctx, owner,
		func() (treeState, error) { return snapshot(ctx, pool) },
		func(s treeState, r Report) string { return checkMounts(ctx, s, r) },
		func(args []string) error { _, e := invoke(ctx, zfsTool, args...); return e },
	)
}
