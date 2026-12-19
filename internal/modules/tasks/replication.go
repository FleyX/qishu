package tasks

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed replication.py
var replicationBody string

//go:embed drill.py
var drillBody string

type DrillEvidence struct {
	Previous  []string `json:"previous,omitempty"`
	At        int64    `json:"at"`
	Status    string   `json:"status"`
	GUID      string   `json:"guid"`
	Readable  bool     `json:"readable"`
	Integrity string   `json:"integrity"`
	Samples   int      `json:"samples"`
	Leftover  string   `json:"leftover"`
	Current   bool     `json:"current"`
}

type Replication struct {
	Peer      string `json:"peer,omitempty"`
	Direction string `json:"direction,omitempty"`
	Source    string `json:"source"`
	Target    string `json:"target"`
	Recursive bool   `json:"recursive"`
	Window    string `json:"window"`
}

type ReplicationItem struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	Point    string `json:"point"`
	GUID     string `json:"guid"`
	Mode     string `json:"mode"`
	Baseline string `json:"baseline"`
}

type replicationPlan struct {
	Drill    *DrillEvidence    `json:"drill,omitempty"`
	Items    []ReplicationItem `json:"items"`
	Anchor   string            `json:"anchor"`
	Revision string            `json:"revision"`
}

type replicaConfig struct {
	Replication
	Anchor   string `json:"anchor,omitempty"`
	Revision string `json:"revision,omitempty"`
}

func (c replicaConfig) encoded() string {
	b, _ := json.Marshal(c)
	return base64.StdEncoding.EncodeToString(b)
}

var peerName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
var replicaName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]*(/[A-Za-z0-9_][A-Za-z0-9_.:-]*)*$`)
var drillPoint = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.:-]*$`)
var hours = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]-([01][0-9]|2[0-3]):[0-5][0-9]$`)

func (p Replication) Valid() bool {
	if p.Direction == "drill" {
		ds, point, ok := strings.Cut(p.Target, "@")
		return ok && ds == p.Source && len(p.Target) <= 255 && replicaName.MatchString(ds) &&
			drillPoint.MatchString(point) && p.Peer == "" && !p.Recursive && validWindow(p.Window)
	}
	src, _, _ := strings.Cut(p.Source, "/")
	dst, _, child := strings.Cut(p.Target, "/")
	return (p.Peer == "" && p.Direction == "" || peerName.MatchString(p.Peer) && (p.Direction == "push" || p.Direction == "pull")) && child && src != dst && len(p.Source) <= 255 && len(p.Target) <= 255 &&
		replicaName.MatchString(p.Source) && replicaName.MatchString(p.Target) &&
		validWindow(p.Window)
}

func validWindow(w string) bool {
	return w == "" || hours.MatchString(w) && w[:5] != w[6:]
}

func (q Request) ReplicaChange() bool {
	return q.Action == "runDrill" || q.Action == "scheduleDrill" || q.Action == "runReplication" || q.Action == "scheduleReplication"
}

func (q Request) IsReplica() bool {
	return q.Action == "listReplication" || q.Action == "previewDrill" || q.Action == "reviewDrill" || q.Action == "cancelDrill" || q.Replication != nil || q.ReplicaChange() || q.Action == "previewReplication" || q.Action == "reviewReplication"
}

const replicaMarker = "# qishu-replica "

func (q Request) ValidReplica() bool {
	d, p := q.Draft, q.Replication
	if q.Action == "cancelDrill" || q.Action == "listReplication" {
		return len(q.Owner) == 64 && p == nil && d == (Draft{}) && !q.Confirmed && q.Schedule == nil && q.Credential == nil && q.Pool == "" && q.Version == "" && q.AuthorizedTarget == ""
	}
	if q.Credential != nil || q.Schedule != nil || p == nil || !p.Valid() || (p.Direction == "drill") != strings.HasSuffix(q.Action, "Drill") || q.Pool != "" || q.Version != "" && (p.Direction == "drill" || d.Calendar == "" || !scheduleID.MatchString(q.Version)) || len(q.Owner) != 64 ||
		d != (Draft{Calendar: d.Calendar, Revision: d.Revision, Success: d.Success}) ||
		!d.validPolicy() || d.Calendar == "" && (p.Window != "" || d.Success != "") {
		return false
	}
	switch q.Action {
	case "previewDrill", "reviewDrill", "previewReplication", "reviewReplication":
		return !q.Confirmed && q.AuthorizedTarget == "" && d.Revision == ""
	case "runDrill", "runReplication":
		return q.Confirmed && q.AuthorizedTarget == "" && d.Calendar == "" && d.Revision != ""
	case "scheduleDrill", "scheduleReplication":
		return q.Confirmed && q.AuthorizedTarget == p.Target && d.Calendar != "" && d.Revision != ""
	}
	return false
}

type replicaGrant struct {
	ticket, spec, revision string
	expires                time.Time
}

var replicaTickets = map[string]replicaGrant{}
var replicaLock sync.Mutex

// 先消费授权再访问磁盘，避免旧确认在失败或替换目标后重复唤醒。
func takeReplica(owner string) replicaGrant {
	replicaLock.Lock()
	defer replicaLock.Unlock()
	old := replicaTickets[owner]
	delete(replicaTickets, owner)
	if !time.Now().Before(old.expires) {
		return replicaGrant{}
	}
	return old
}

func issueReplica(owner, spec, revision string) string {
	replicaLock.Lock()
	defer replicaLock.Unlock()
	now := time.Now()
	for k, v := range replicaTickets {
		if !now.Before(v.expires) {
			delete(replicaTickets, k)
		}
	}
	ticket := rand.Text()
	replicaTickets[owner] = replicaGrant{ticket, spec, revision, now.Add(2 * time.Minute)}
	return ticket
}

func (p Replication) unitTemplate() (string, string) {
	destination := p.Target
	if p.Direction == "push" {
		destination = p.Peer + "|" + destination
	}
	prefix, body := "qishu-replica_", replicationBody
	if p.Direction == "drill" {
		prefix, body = "qishu-drill_", drillBody
	}
	return prefix + hash(destination)[:20], body
}

func replicate(ctx context.Context, q Request) Result {
	if !q.ValidReplica() {
		return Result{Code: "invalid"}
	}
	if q.Action == "cancelDrill" {
		takeReplica(q.Owner)
		return Result{Code: "ok"}
	}
	if q.Action == "listReplication" {
		return listReplication(ctx)
	}
	p, d := *q.Replication, q.Draft
	spec := (replicaConfig{Replication: p}).encoded() + "|" + d.Calendar + "|" + d.Success
	name, body := p.unitTemplate()
	grant := takeReplica(q.Owner)
	var anchor string
	if q.Version != "" {
		old, task, savedAnchor, ok := readReplica(name+".timer", readFile)
		if !ok || !task.matches(p, q.Version) {
			return Result{Code: "conflict"}
		}
		control, _ := inspect(ctx, old)
		if control == nil || control.Running || len(control.Dependencies) > 0 {
			return Result{Code: "conflict"}
		}
		old.Revision = editRevision(old, !control.Enabled)
		spec += "|" + old.Revision
		old.Calendar, old.Success = d.Calendar, d.Success
		// 编辑调度不升级已核实的旧版执行器。
		_, runner, _ := strings.Cut(old.Script, " <<'PY'\n")
		body = strings.TrimSuffix(runner, "PY\n")
		d = old
		anchor = savedAnchor
	}
	if q.ReplicaChange() && (grant.ticket != q.Draft.Revision || grant.spec != spec) {
		return Result{Code: "conflict"}
	}
	review := q.Action == "reviewReplication" || q.Action == "reviewDrill"
	r := Result{Code: "ok"}
	if q.Action == "reviewReplication" {
		// 历史失败只属于目标名，不能替代当前恢复点身份核验。
		failures, err := ReplicaFailures(ctx)
		if err == nil {
			for _, e := range failures {
				if strings.HasPrefix(e.Service, name+"_") {
					r.ReplicaFailure = max(r.ReplicaFailure, e.Runs[0].End)
				}
			}
		}
	}
	if d.Calendar != "" && !review {
		r = preview(ctx, d)
		if r.Code != "ok" {
			return r
		}
	}
	// 手动预览单次授权，时间窗口只限制独立调度。
	config := replicaConfig{Replication: p}
	config.Window = ""
	config.Anchor = anchor
	operation := "preview"
	if q.Action == "reviewDrill" {
		operation = "review"
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-c", body, operation, config.encoded())
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C"}
	out, err := cmd.Output()
	var plan replicationPlan
	if err != nil || json.Unmarshal(out, &plan) != nil || plan.Anchor == "" && q.Action != "reviewDrill" || len(plan.Items) > 0 && plan.Revision == "" {
		if q.Action == "reviewReplication" {
			r.ReplicaBlocked = true
			return r
		}
		return Result{Code: "conflict"}
	}
	if q.Action == "reviewDrill" {
		r.Drill = plan.Drill
		r.ReplicaBlocked = len(plan.Items) == 0
	}
	if anchor != "" && plan.Anchor != anchor {
		return Result{Code: "conflict"}
	}
	if len(plan.Items) == 0 {
		if q.ReplicaChange() {
			return Result{Code: "conflict"}
		}
		return r
	}
	r.Replication = plan.Items
	if review {
		return r
	}
	config.Window = p.Window
	config.Anchor = plan.Anchor
	config.Revision = plan.Revision
	if !q.ReplicaChange() {
		r.Draft = Draft{Revision: issueReplica(q.Owner, spec, plan.Revision), Calendar: d.Calendar, Success: d.Success}
		return r
	}
	if grant.revision != plan.Revision || !time.Now().Before(grant.expires) {
		return Result{Code: "conflict"}
	}
	if q.Action == "scheduleReplication" || q.Action == "scheduleDrill" {
		config.Revision = ""
		d.Name = name + ".timer"
		d.User = "root"
		if q.Version == "" {
			d.Revision = ""
		}
		mode := "local"
		if p.Peer != "" || p.Direction == "drill" {
			mode = p.Direction
		}
		d.Script = replicaMarker + mode + "\nexec /usr/bin/python3 -I - run " + config.encoded() + " <<'PY'\n" + body + "PY\n"
		saved := edit(ctx, Request{Action: "save", Confirmed: true, AuthorizedTarget: d.Name, Draft: d}, replicaEdit)
		saved.Draft = Draft{Name: d.Name}
		return saved
	}
	// 传输由 PID 1 接管，Helper 的短期限只覆盖提交。
	run := exec.CommandContext(ctx, "/usr/bin/systemd-run", "--no-block", "--collect", "--expand-environment=no", "--unit="+name+"_"+hash(grant.ticket)[:12], "/usr/bin/python3", "-I", "-c", body, "run", config.encoded())
	if run.Run() != nil {
		return Result{Code: "unknown"}
	}
	return Result{Code: "ok"}
}

type ReplicaTask struct {
	Replication
	Timer    string `json:"timer"`
	Calendar string `json:"calendar"`
	Success  string `json:"success"`
	Version  string `json:"version"`
}

func (task ReplicaTask) matches(next Replication, version string) bool {
	next.Window = task.Window
	return task.Version == version && task.Replication == next
}

func readReplica(name string, read func(string) (string, bool)) (Draft, ReplicaTask, string, bool) {
	d, reason := loadDraft(name, map[string]string{"root": "0:0"}, false, read)
	c, _, ok := parseReplica(d)
	if reason != "" || !ok || c.Direction == "drill" {
		return Draft{}, ReplicaTask{}, "", false
	}
	d.Revision = revision(d, "0:0", scriptIdentity(d))
	return d, ReplicaTask{c.Replication, name, d.Calendar, d.Success, d.Revision}, c.Anchor, true
}

func listReplication(ctx context.Context) Result {
	entries, err := os.ReadDir(units)
	if err != nil {
		return Result{Code: "unavailable"}
	}
	r := Result{Code: "ok"}
	// 给 Helper 的 256 KiB 响应帧预留信封和其他字段。
	remaining := 240 << 10
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "qishu-replica_") || !ValidName.MatchString(name) {
			continue
		}
		if ctx.Err() != nil {
			r.ReplicaPartial = true
			break
		}
		_, task, _, ok := readReplica(name, readFile)
		if !ok {
			r.ReplicaPartial = true
			continue
		}
		encoded, _ := json.Marshal(task)
		remaining -= len(encoded) + 1
		if remaining < 0 {
			r.ReplicaPartial = true
			break
		}
		r.ReplicaTasks = append(r.ReplicaTasks, task)
	}
	return r
}
