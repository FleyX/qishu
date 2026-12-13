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

	"qishu/internal/modules/zfs"
)

type Retention struct {
	Recent  int `json:"recent"`
	Hours   int `json:"hours"`
	Hourly  int `json:"hourly"`
	Daily   int `json:"daily"`
	Weekly  int `json:"weekly"`
	Monthly int `json:"monthly"`
	Yearly  int `json:"yearly"`
}

func (r *Retention) valid() bool {
	if r == nil {
		return true
	}
	for _, n := range []int{r.Recent, r.Hours, r.Hourly, r.Daily, r.Weekly, r.Monthly, r.Yearly} {
		if n < 0 || n > 1000000 {
			return false
		}
	}
	return *r != (Retention{})
}

type RetentionDecision struct {
	Name   string `json:"name"`
	Action string `json:"action"`
	Reason string `json:"reason"`
}

type SnapshotSchedule struct {
	Dataset   string               `json:"dataset"`
	Recursive bool                 `json:"recursive"`
	Start     string               `json:"start"`
	End       string               `json:"end"`
	PoolID    string               `json:"poolId,omitempty"`
	Items     []zfs.SnapshotTarget `json:"items,omitempty"`
	Retention *Retention           `json:"retention,omitempty"`
	Decisions []RetentionDecision  `json:"decisions,omitempty"`
	Ticket    string               `json:"ticket,omitempty"`
}

type snapshotJob struct {
	SnapshotSchedule
	Timer string `json:"timer"`
	ID    string `json:"id"`
}

//go:embed schedule.py
var scheduleBody string

//go:embed retention.py
var retentionBody string

var scheduleName = regexp.MustCompile(`^qishu-snap_[a-z0-9_]{1,35}\.timer$`)
var clockTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
var scheduleID = regexp.MustCompile(`^[0-9a-f]{64}$`)
var scheduleGrants zfs.SnapshotGrants

const scheduleMarker = "# qishu-snapshot-schedule\n"
const jobHeader = scheduleMarker + "exec /usr/bin/python3 -I - "

func (j snapshotJob) header() string {
	raw, _ := json.Marshal(j)
	return jobHeader + base64.RawStdEncoding.EncodeToString(raw) + " <<'PY'\n"
}

func (j snapshotJob) script() string {
	body := scheduleBody
	if j.Retention != nil {
		body = retentionBody + body
	}
	return j.header() + body + "PY\n"
}

// 03 的原始模板没有保留字段，只接受完全相同的头、正文摘要和结尾。
func (j snapshotJob) matches(script string) bool {
	if script == j.script() {
		return true
	}
	body, ok := strings.CutPrefix(script, j.header())
	body, end := strings.CutSuffix(body, "PY\n")
	return j.Retention == nil && ok && end && hash(body) == "e58adb6e246e0061ce470bf7770463137fb9b11683b49e05f4206b71e24318fc"
}

func (j snapshotJob) previewRetention(ctx context.Context) ([]RetentionDecision, error) {
	raw, _ := json.Marshal(j)
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-", base64.RawStdEncoding.EncodeToString(raw), "preview")
	cmd.Stdin = strings.NewReader(retentionBody + scheduleBody)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var rows []RetentionDecision
	err = json.Unmarshal(out, &rows)
	return rows, err
}

func (s SnapshotSchedule) validWindow() bool {
	return s.Retention.valid() && s.Decisions == nil && clockTime.MatchString(s.Start) && (clockTime.MatchString(s.End) || s.Start == "00:00" && s.End == "24:00") && s.Start != s.End
}

func parseJob(d Draft) (snapshotJob, bool) {
	var j snapshotJob
	key, _, _ := strings.Cut(strings.TrimPrefix(d.Script, jobHeader), " ")
	raw, e := base64.RawStdEncoding.DecodeString(key)
	if e != nil || json.Unmarshal(raw, &j) != nil || d.Name != j.Timer ||
		!scheduleName.MatchString(j.Timer) || !scheduleID.MatchString(j.ID) ||
		!j.validWindow() || j.Ticket != "" || !j.matches(d.Script) {
		return snapshotJob{}, false
	}
	if d.User != "root" || d.Source != "" || d.Reference != "" || d.Calendar == "" ||
		d.Persistent || d.Boot != 0 || d.Timeout != 0 || d.Retries != 0 || d.Interval != 0 {
		return snapshotJob{}, false
	}
	return j, true
}

func (q Request) IsSchedule() bool {
	return q.Action == "openSchedule" || q.Action == "previewSchedule" || q.Action == "saveSchedule"
}

func scheduleSnapshot(ctx context.Context, q Request) Result {
	bad := Result{Code: "invalid"}
	conflict := Result{Code: "conflict"}
	d := q.Draft
	save := q.Action == "saveSchedule"
	if !scheduleName.MatchString(d.Name) || !scheduleID.MatchString(q.Owner) || q.Pool != "" || save != q.Confirmed || save && q.AuthorizedTarget != d.Name || !save && q.AuthorizedTarget != "" {
		return bad
	}
	if q.Action == "openSchedule" {
		if q.Schedule != nil || q.Version != "" || q.AllowWake || d != (Draft{Name: d.Name}) {
			return bad
		}
		r := Edit(ctx, Request{Action: "open", Draft: d})
		if r.Code != "ok" {
			return r
		}
		j, ok := parseJob(r.Draft)
		if !ok {
			return conflict
		}
		r.ScheduleID = j.ID
		r.Schedule = &j.SnapshotSchedule
		r.Draft = Draft{Name: d.Name, Revision: r.Draft.Revision, Calendar: r.Draft.Calendar, Success: r.Draft.Success}
		return r
	}
	allowed := Draft{Name: d.Name, Revision: d.Revision, Calendar: d.Calendar, Success: d.Success}
	if d != allowed || !d.validPolicy() || d.Calendar == "" || q.Schedule == nil ||
		!q.Schedule.validWindow() || q.Schedule.Ticket != "" ||
		(save || q.AllowWake) != (q.Version != "") || save && q.AllowWake {
		return bad
	}
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		return Result{Code: "unavailable"}
	}
	var id string
	if d.Revision != "" {
		current, issue := readDraft(d.Name, accounts())
		j, ok := parseJob(current)
		if issue != "" || !ok {
			return conflict
		}
		c, _ := inspect(ctx, current)
		if c == nil || len(c.Dependencies) > 0 || d.Revision != editRevision(current, !c.Enabled) {
			return conflict
		}
		id = j.ID
	} else if !absent(units+d.Name) || !absent(units+d.service()) {
		return conflict
	}
	r := preview(ctx, d)
	if r.Code != "ok" {
		return r
	}
	s := *q.Schedule
	binding, _ := json.Marshal([]any{q.Owner, d, s.Start, s.End, s.Retention, r.Zone, r.Times})
	// 占位名与执行时的名称等长，仅用于核对 ZFS 名称长度。
	f := zfs.SnapshotFrame{Owner: hash(string(binding)), Confirmed: save}
	f.Dataset = s.Dataset
	f.Recursive = s.Recursive
	f.Name = "auto-0000000000000000-00000000-000000"
	f.PoolID = s.PoolID
	f.Items = s.Items
	if save {
		f.Version = q.Version
	} else {
		f.Wake = q.Version
	}
	scope := scheduleGrants.ScheduleScope(ctx, f)
	r.Draft = d
	r.Schedule = &s
	switch scope.Code {
	case "wake":
		s.Ticket = scope.Wake
		return r
	case "preview", "ok":
		s.Items = scope.Items
		s.PoolID = scope.PoolID
	case "unavailable":
		return Result{Code: "unavailable"}
	default:
		return conflict
	}
	if id == "" {
		id = hash(rand.Text())
	}
	job := snapshotJob{s, d.Name, id}
	d.Script = job.script()
	if len(d.Script) > 32768 {
		return Result{Code: "script"}
	}
	if !save {
		if s.Retention != nil {
			rows, err := job.previewRetention(ctx)
			if err != nil {
				return Result{Code: "unavailable"}
			}
			s.Decisions = rows
		}
		s.Ticket = scope.Version
		return r
	}
	d.User = "root"
	result := edit(ctx, Request{Action: "save", Draft: d, Confirmed: true, AuthorizedTarget: d.Name}, scheduleEdit)
	result.Draft = Draft{Name: d.Name}
	return result
}

// 独立脚本仅发布身份摘要、定时器和策略代次，Web 无需读取特权脚本。
func SnapshotOwner(identity string) (string, string) {
	raw, ok := readFile("/var/lib/qishu-snapshots/" + hash(identity))
	name, id, _ := strings.Cut(raw, " ")
	if !ok || !scheduleName.MatchString(name) || !scheduleID.MatchString(id) {
		return "", ""
	}
	return name, id
}
