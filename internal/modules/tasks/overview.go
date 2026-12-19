package tasks

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"qishu/internal/database/schema"
	"qishu/internal/modules/zfs"
	"sort"
	"strings"
)

//go:embed overview.py
var overviewBody string

type DrillRecord struct {
	Point             string
	At, End           int64
	Status, Integrity string
	Samples           int
	Readable          bool
	Identity          [][3]string
}
type ProtectionPlan struct {
	Timer, Kind, Dataset, Target string
	Recursive                    bool
	PoolID                       string
	Scope                        map[string]string
}
type ProtectionEvidence struct {
	Offsite                      map[string]int64
	DrillPartial, OffsitePartial bool
	Plans                        []ProtectionPlan
	Drills                       []DrillRecord
	Partial                      bool
}

func protectionPlan(d Draft, cloud func(Draft) bool) (ProtectionPlan, bool) {
	p := ProtectionPlan{Timer: d.Name}
	if d.User != "root" || d.Calendar == "" || d.Reference != "" || d.Source != "" {
		return p, false
	}
	if j, ok := parseJob(d); ok {
		p.Kind = "snapshot"
		p.Dataset = j.Dataset
		p.Recursive = j.Recursive
		p.PoolID = j.PoolID
		p.Scope = map[string]string{}
		for _, item := range j.Items {
			p.Scope[item.Dataset] = item.ID
		}
		return p, true
	}
	if cloud != nil && cloud(d) {
		p.Kind = "cloud"
		return p, true
	}
	c, direction, ok := parseReplica(d)
	if !ok {
		return p, false
	}
	p.Kind = direction
	p.Dataset = c.Source
	p.Target = c.Target
	p.Recursive = c.Recursive
	if direction == "pull" {
		p.Dataset = c.Target
		p.Target = c.Source
	}
	return p, true
}

func parseReplica(d Draft) (replicaConfig, string, bool) {
	if d.User != "root" || d.Calendar == "" || d.Reference != "" || d.Source != "" {
		return replicaConfig{}, "", false
	}
	first, rest, _ := strings.Cut(d.Script, "\n")
	mode, ok := strings.CutPrefix(first, replicaMarker)
	if !ok {
		return replicaConfig{}, "", false
	}
	const prefix = "exec /usr/bin/python3 -I - run "
	key, _, _ := strings.Cut(strings.TrimPrefix(rest, prefix), " ")
	raw, e := base64.StdEncoding.DecodeString(key)
	var c replicaConfig
	if e != nil || json.Unmarshal(raw, &c) != nil || !c.Valid() || !scheduleID.MatchString(c.Anchor) || c.Revision != "" {
		return replicaConfig{}, "", false
	}
	unit, body := c.unitTemplate()
	direction := c.Direction
	if direction == "" {
		direction = "local"
	}
	script, ok := strings.CutPrefix(rest, prefix+c.encoded()+" <<'PY'\n")
	runner, closed := strings.CutSuffix(script, "PY\n")
	// 已安装的旧复制任务仍可读取计划，但没有按原生身份记录的成功时间。
	legacy := direction != "drill" && hash(runner) == "6bc544d52500da859694ae671b9503f61f566f64ad59e3c57534f362193e19e9"
	if d.Name != unit+".timer" || mode != direction || !ok || !closed || runner != body && !legacy {
		return replicaConfig{}, "", false
	}
	return c, direction, true
}

func ProtectionPlans(ctx context.Context, cloud func(Draft) bool) ProtectionEvidence {
	var out ProtectionEvidence
	entries, e := os.ReadDir(units)
	if e != nil {
		out.Partial = true
	}
	for _, entry := range entries {
		name := entry.Name()
		if !ValidName.MatchString(name) || !marked(units+name) {
			continue
		}
		if ctx.Err() != nil {
			out.Partial = true
			break
		}
		d, reason := loadDraft(name, map[string]string{"root": "0:0"}, false, readFile)
		if reason == "identity" || reason == "external" {
			continue
		}
		if reason != "" {
			out.Partial = true
			continue
		}
		if p, ok := protectionPlan(d, cloud); ok {
			out.Plans = append(out.Plans, p)
		} else if strings.HasPrefix(d.Script, replicaMarker) || strings.HasPrefix(d.Script, scheduleMarker) || strings.HasPrefix(d.Script, "# qishu-cloud ") {
			out.Partial = true
		}
	}
	return out
}
func ReadProtection(ctx context.Context, cloud func(Draft) bool) ProtectionEvidence {
	out := ProtectionPlans(ctx, cloud)
	var drills ProtectionEvidence
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-")
	cmd.Stdin = strings.NewReader("__name__='overview'\n" + drillBody + "\n" + overviewBody)
	raw, e := cmd.Output()
	if e != nil || json.Unmarshal(raw, &drills) != nil {
		out.Partial, out.DrillPartial, out.OffsitePartial = true, true, true
		return out
	}
	out.Partial = out.Partial || drills.Partial
	out.Drills = drills.Drills
	out.Offsite = drills.Offsite
	out.DrillPartial, out.OffsitePartial = drills.DrillPartial, drills.OffsitePartial
	return out
}

// Helper 帧为计划预留优先级，同一恢复点的两份证据一起保留或省略。
func (ev ProtectionEvidence) Bounded(limit int) ProtectionEvidence {
	out := ProtectionEvidence{Partial: ev.Partial, DrillPartial: ev.DrillPartial, OffsitePartial: ev.OffsitePartial}
	header, _ := json.Marshal(out)
	left := limit - len(header) - 1
	for _, p := range ev.Plans {
		raw, _ := json.Marshal(p)
		left -= len(raw) + 1
		if left < 0 {
			out.Partial, out.DrillPartial, out.OffsitePartial = true, true, true
			return out
		}
		out.Plans = append(out.Plans, p)
	}
	receipts, _ := json.Marshal(ev.Offsite)
	if len(receipts) <= left {
		out.Offsite = ev.Offsite
		left -= len(receipts)
	} else {
		out.Partial, out.OffsitePartial = true, true
	}
	for i := 0; i < len(ev.Drills); {
		j := i + 1
		for j < len(ev.Drills) && ev.Drills[j].Point == ev.Drills[i].Point {
			j++
		}
		raw, _ := json.Marshal(ev.Drills[i:j])
		left -= len(raw)
		if left < 0 {
			out.Partial, out.DrillPartial = true, true
			break
		}
		out.Drills = append(out.Drills, ev.Drills[i:j]...)
		i = j
	}
	return out
}

type Overview struct {
	Partial bool          `json:"partial"`
	Skipped []string      `json:"skipped"`
	Failed  []string      `json:"failed"`
	Rows    []*Coverage   `json:"rows"`
	Cloud   []PlanSummary `json:"cloud"`
}
type Coverage struct {
	Identity                     string      `json:"identity"`
	Goal                         Goal        `json:"goal"`
	Checks                       []GoalCheck `json:"checks"`
	Offsite                      int64       `json:"offsite"`
	drillPartial, offsitePartial bool
	Dataset                      string         `json:"dataset"`
	State                        string         `json:"state"`
	Count                        int            `json:"count"`
	Latest                       string         `json:"latest"`
	Created                      int64          `json:"created"`
	Copies                       []string       `json:"copies"`
	Plans                        []PlanSummary  `json:"plans"`
	Drills                       []DrillSummary `json:"drills"`
}
type PlanSummary struct {
	Timer         string   `json:"timer"`
	Kind          string   `json:"kind"`
	Active        string   `json:"active"`
	Boot          string   `json:"boot"`
	Rules         []string `json:"rules"`
	Result        string   `json:"result"`
	At            int64    `json:"at"`
	Success       int64    `json:"success"`
	Partial       bool     `json:"partial"`
	Target        string   `json:"target"`
	Match         string   `json:"match,omitempty"`
	ManualFailure int64    `json:"manualFailure,omitempty"`
}
type DrillSummary struct {
	Point     string `json:"point"`
	At        int64  `json:"at"`
	End       int64  `json:"end"`
	Result    string `json:"result"`
	Readable  bool   `json:"readable"`
	Integrity string `json:"integrity"`
	Samples   int    `json:"samples"`
	Current   bool   `json:"current"`
}

func (a Archive) summarize(ctx context.Context, p ProtectionPlan, t Task) PlanSummary {
	s := PlanSummary{Timer: p.Timer, Kind: p.Kind, Target: p.Target, Active: t.Active, Boot: t.Boot, Rules: append([]string{}, t.Rules...), Result: "unknown", Partial: true}
	if t.Owner != "managed" || a.Read == nil || !ValidName.MatchString(p.Timer) {
		return s
	}
	service := Draft{Name: p.Timer}.service()
	e, err := a.Read(ctx, p.Timer, "")
	if err == nil {
		if e.Service != service || a.save(ctx, p.Timer, e) != nil {
			return s
		}
		s.Partial = e.Partial
	}
	// 任务中心只显示最近 500 条。这里单独查询保留期，读取失败也不跨服务借用历史。
	r, err := schema.New(a.DB).ProtectionRun(ctx, schema.ProtectionRunParams{Timer: p.Timer, Service: service, Cutoff: a.Cutoff()})
	if err != nil {
		s.Partial = s.Partial || err != sql.ErrNoRows
		return s
	}
	s.Success = r.Success
	if !s.Partial || r.Result != "success" {
		s.At = max(r.Started, r.Ended)
		s.Result = r.Result
	}
	return s
}

func (a Archive) Overview(ctx context.Context, inventory Reader, pools zfs.Reader, interactive bool, read func(context.Context) (ProtectionEvidence, error)) (Overview, error) {
	points, inv, e := zfs.ProtectionPoints(ctx, pools, interactive)
	if e != nil || inv.Mode != "native" {
		return Overview{}, ErrTarget
	}
	ev := ProtectionEvidence{Partial: true, DrillPartial: true, OffsitePartial: true}
	if read != nil {
		if v, err := read(ctx); err == nil {
			ev = v
		}
	}
	var plans []PlanSummary
	active := map[string]Task{}
	if inventory != nil {
		list, err := inventory(ctx)
		ev.Partial = ev.Partial || err != nil || list.Partial
		for _, t := range list.Items {
			active[t.Name] = t
		}
	}
	failures := map[string]int64{}
	if a.ReplicaFailures != nil && len(ev.Plans) > 0 {
		batch, err := a.ReplicaFailures(ctx)
		if err != nil {
			ev.Partial = true
		} else {
			for _, e := range batch {
				if !manualReplicaUnit.MatchString(e.Service) || !strings.HasPrefix(e.Service, "qishu-replica_") {
					continue
				}
				timer := e.Service[:strings.LastIndexByte(e.Service, '_')] + ".timer"
				for _, r := range e.Runs {
					if r.Result == "failed" {
						failures[timer] = max(failures[timer], r.End)
					}
				}
			}
		}
	}
	for _, p := range ev.Plans {
		s := a.summarize(ctx, p, active[p.Timer])
		s.ManualFailure = failures[p.Timer]
		plans = append(plans, s)
	}
	return coverage(points, inv, ev, plans), nil
}

func coverage(points map[string]zfs.PointIdentity, inv zfs.Snapshots, ev ProtectionEvidence, plans []PlanSummary) Overview {
	out := Overview{Rows: []*Coverage{}, Cloud: []PlanSummary{}, Skipped: []string{}, Partial: ev.Partial || !inv.Available || len(inv.Failed) > 0 || len(inv.Skipped) > 0, Failed: inv.Failed}
	for _, p := range inv.Skipped {
		out.Skipped = append(out.Skipped, p.Pool)
	}
	rows := map[string]*Coverage{}
	row := func(ds string) *Coverage {
		if rows[ds] == nil {
			rows[ds] = &Coverage{Dataset: ds, Copies: []string{}, Plans: []PlanSummary{}, Drills: []DrillSummary{}}
		}
		return rows[ds]
	}
	// 相同快照 GUID 只能证明两池仍各有一个时点，不能推断传输方向或整棵树成功。
	byGUID := map[string][]string{}
	for name, id := range points {
		ds, _, snap := strings.Cut(name, "@")
		r := row(ds)
		if !snap {
			continue
		}
		byGUID[id.GUID] = append(byGUID[id.GUID], name)
		r.Count++
		if id.Created > r.Created || id.Created == r.Created && name > r.Latest {
			r.Latest = name
			r.Created = id.Created
		}
	}
	for _, names := range byGUID {
		for _, name := range names {
			ds, _, _ := strings.Cut(name, "@")
			for _, other := range names {
				if points[name].PoolID != points[other].PoolID {
					row(ds).Copies = append(row(ds).Copies, other)
				}
			}
		}
	}
	for _, d := range ev.Drills {
		ds, _, _ := strings.Cut(d.Point, "@")
		current := len(d.Identity) == 3
		for _, anchor := range d.Identity {
			v, ok := points[anchor[0]]
			current = current && ok && v.GUID == anchor[1] && v.TXG == anchor[2]
		}
		r := row(ds)
		r.Drills = append(r.Drills, DrillSummary{d.Point, d.At, d.End, d.Status, d.Readable, d.Integrity, d.Samples, current})
	}
	for _, p := range ev.Plans {
		if p.Kind != "cloud" {
			row(p.Dataset)
		}
		for name := range p.Scope {
			row(name)
		}
	}
	for i, p := range ev.Plans {
		if p.Kind == "cloud" {
			out.Cloud = append(out.Cloud, plans[i])
			continue
		}
		// 定时快照只覆盖已绑定的范围，新增后代不继承旧任务的执行证据。
		if p.Kind == "snapshot" {
			for name := range rows {
				if name == p.Dataset || p.Recursive && strings.HasPrefix(name, p.Dataset+"/") {
					v := points[name]
					if v.GUID == "" || v.GUID != p.Scope[name] || v.PoolID != p.PoolID {
						plans[i].Partial = true
					}
				}
			}
		}
		for name, r := range rows {
			if p.Kind == "snapshot" && name != p.Dataset && p.Scope[name] == "" {
				continue
			}
			if name == p.Dataset || p.Recursive && strings.HasPrefix(name, p.Dataset+"/") {
				s := plans[i]
				if p.Recursive && s.Target != "" {
					s.Target += strings.TrimPrefix(name, p.Dataset)
				}
				switch s.Kind {
				case "push", "pull":
					s.Match = "unknown"
				case "local":
					s.Match = "missing"
					if len(inv.Failed) > 0 || len(inv.Skipped) > 0 || !inv.Available || points[name].GUID == "" {
						s.Match = "unknown"
					}
					for _, copy := range r.Copies {
						if strings.HasPrefix(copy, s.Target+"@") {
							s.Match = "present"
							break
						}
					}
				}
				r.Plans = append(r.Plans, s)
			}
		}
	}
	for _, r := range rows {
		sort.Strings(r.Copies)
		r.Identity = GoalIdentity(points[r.Dataset])
		r.Offsite = ev.Offsite[r.Identity]
		r.drillPartial, r.offsitePartial = ev.DrillPartial, ev.OffsitePartial
		switch {
		case len(r.Copies) > 0:
			r.State = "copy"
		case out.Partial || points[r.Dataset].GUID == "":
			r.State = "unknown"
		case r.Count > 0:
			r.State = "local"
		default:
			r.State = "none"
		}
		for _, p := range r.Plans {
			if (p.Kind == "push" || p.Kind == "pull") && r.State != "copy" {
				r.State = "unknown"
			}
		}
		out.Rows = append(out.Rows, r)
	}
	sort.Slice(out.Rows, func(i, j int) bool { return out.Rows[i].Dataset < out.Rows[j].Dataset })
	return out
}
