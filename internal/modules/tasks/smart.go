package tasks

import (
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"regexp"
	"strings"

	"qishu/internal/modules/disks"
)

type SmartPlan struct {
	Targets  []string `json:"targets"`
	Test     string   `json:"test"`
	Skip     bool     `json:"skip"`
	Parallel bool     `json:"parallel"`
}

var smartName = regexp.MustCompile(`^qishu-smart_[a-z0-9_]{1,33}\.timer$`)
var smartID = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (p *SmartPlan) valid() bool {
	if p == nil || len(p.Targets) == 0 || len(p.Targets) > 32 || p.Test != "short" && p.Test != "long" {
		return false
	}
	seen := map[string]bool{}
	for _, id := range p.Targets {
		if !smartID.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

const smartMarker = "# qishu-smart "

//go:embed smart.py
var smartBody string

func (p SmartPlan) script(name string) string {
	b, _ := json.Marshal(p)
	return smartMarker + string(b) + "\nexec /usr/bin/python3 -I - '" + name + "' '" + string(b) + "' <<'PY'\n" + smartBody + "PY\n"
}

// 只有完整脚本与受管模板一致才允许在磁盘页维护。
func parseSmart(d Draft) *SmartPlan {
	line, _, _ := strings.Cut(d.Script, "\n")
	var p SmartPlan
	if !smartName.MatchString(d.Name) || d.User != "root" || json.Unmarshal([]byte(strings.TrimPrefix(line, smartMarker)), &p) != nil || !p.valid() || d.Script != p.script(d.Name) {
		return nil
	}
	return &p
}

func (q Request) ValidSmart() bool {
	d := q.Draft
	if !smartName.MatchString(d.Name) || d != (Draft{Name: d.Name, Calendar: d.Calendar, Revision: d.Revision}) || q.Version != "" || q.Owner != "" || q.Schedule != nil || q.Pool != "" || q.Replication != nil || q.Credential != nil {
		return false
	}
	if q.Action == "openSmart" {
		return q.Smart == nil && !q.Confirmed && q.AuthorizedTarget == "" && d.Calendar == "" && d.Revision == ""
	}
	return q.Action == "saveSmart" && q.Confirmed && q.AuthorizedTarget == d.Name && q.Smart.valid() && d.Calendar != ""
}

func smart(ctx context.Context, q Request) Result {
	if !q.ValidSmart() {
		return Result{Code: "invalid"}
	}
	d := q.Draft
	if q.Action == "openSmart" {
		r := Edit(ctx, Request{Action: "open", Draft: d})
		if r.Code != "ok" {
			return r
		}
		r.Smart = parseSmart(r.Draft)
		if r.Smart == nil {
			return Result{Code: "conflict"}
		}
		r.Draft.Script = ""
		return r
	}
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		return Result{Code: "unavailable"}
	}
	inv, err := disks.New("native")(ctx, true)
	if err != nil {
		return Result{Code: "unavailable"}
	}
	ids := map[string]bool{}
	for _, disk := range inv.Items {
		if disk.Identity == "known" && disk.State == "online" && (strings.HasPrefix(disk.Name, "sd") || strings.HasPrefix(disk.Name, "nvme")) {
			ids[disk.Fingerprint] = true
		}
	}
	for _, id := range q.Smart.Targets {
		if !ids[id] {
			return Result{Code: "conflict"}
		}
	}
	d.User = "root"
	d.Script = q.Smart.script(d.Name)
	r := edit(ctx, Request{Action: "save", Draft: d, Confirmed: true, AuthorizedTarget: d.Name}, smartEdit)
	r.Draft.Script = ""
	return r
}
