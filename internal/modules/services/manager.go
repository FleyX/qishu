package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

type Request struct {
	Action    string `json:"action"`
	Name      string `json:"name,omitempty"`
	Ticket    string `json:"ticket,omitempty"`
	Confirmed bool   `json:"confirmed,omitempty"`
}
type Frame struct {
	Owner  string  `json:"owner"`
	Admin  bool    `json:"admin"`
	Target string  `json:"target,omitempty"`
	Query  Request `json:"query"`
}
type Unit struct {
	Name   string `json:"name"`
	Active string `json:"active"`
	Sub    string `json:"sub"`
	Boot   string `json:"boot"`
}
type Detail struct {
	Unit
	Dependencies []string `json:"dependencies"`
	Actions      []string `json:"actions"`
	Reason       string   `json:"reason"`
	Critical     bool     `json:"critical"`
}
type Result struct {
	StopStamp string  `json:"stopStamp,omitempty"`
	Code      string  `json:"code"`
	Units     []Unit  `json:"units,omitempty"`
	Detail    *Detail `json:"detail,omitempty"`
	Ticket    string  `json:"ticket,omitempty"`
}

var nameRE = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.:@-]*\.service$`)
var ownerRE = regexp.MustCompile(`^[0-9a-f]{64}$`)
var ticketRE = regexp.MustCompile(`^[A-Z2-7]{26}$`)
var criticalRE = regexp.MustCompile(`(?i)ssh|network|smb|nmb|samba|winbind|nfs|rpc|dhcp|ifup|ifdown|connman|wpa|firewall|nftables|iptables|resolved|wireguard|vpn|tailscale|iscsi|dnsmasq|netplan`)

func Critical(name string) bool { return criticalRE.MatchString(name) }
func (q Request) Valid() bool {
	if q.Action == "list" {
		return q == (Request{Action: "list"})
	}
	if !nameRE.MatchString(q.Name) || len(q.Name) > 255 {
		return false
	}
	switch q.Action {
	case "detail":
		return !q.Confirmed && q.Ticket == ""
	case "start", "stop", "restart", "reload", "enable", "disable", "reset-failed":
		return q.Confirmed && ticketRE.MatchString(q.Ticket) || !q.Confirmed && q.Ticket == ""
	}
	return false
}
func (f Frame) Valid() bool {
	q := f.Query
	if !ownerRE.MatchString(f.Owner) || !q.Valid() || (!f.Admin && q.Action != "list") {
		return false
	}
	if q.Confirmed && Critical(q.Name) {
		return f.Target == q.Name
	}
	return f.Target == ""
}

type evidence map[string]string
type grant struct {
	digest [32]byte
	until  time.Time
}
type Manager struct {
	mu      sync.Mutex
	grants  map[string]grant
	inspect func(context.Context, string) (evidence, error)
	run     func(context.Context, ...string) (string, error)
}

func Native() *Manager { return &Manager{inspect: inspect, run: systemctl} }
func (m *Manager) Apply(ctx context.Context, f Frame) Result {
	if !f.Valid() {
		return Result{Code: "unsafe"}
	}
	if !m.mu.TryLock() {
		return Result{Code: "unavailable"}
	}
	defer m.mu.Unlock()
	q := f.Query
	if q.Action == "list" {
		return m.list(ctx)
	}
	g := m.grants[q.Ticket]
	if q.Confirmed {
		delete(m.grants, q.Ticket)
		if !time.Now().Before(g.until) {
			return Result{Code: "changed"}
		}
	}
	p, err := m.inspect(ctx, q.Name)
	if err != nil {
		return Result{Code: "unavailable"}
	}
	d := describe(q.Name, p)
	r := Result{Code: "ok", Detail: &d}
	if q.Action == "detail" {
		return r
	}
	if !slices.Contains(d.Actions, q.Action) {
		return Result{Code: "unsafe", Detail: &d}
	}
	encoded, err := json.Marshal(p, json.Deterministic(true))
	if err != nil {
		return Result{Code: "unavailable"}
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%s/%s", f.Owner, q.Name, q.Action, encoded)))
	if !q.Confirmed {
		if m.grants == nil {
			m.grants = make(map[string]grant)
		}
		for k, v := range m.grants {
			if !time.Now().Before(v.until) {
				delete(m.grants, k)
			}
		}
		if len(m.grants) >= 512 {
			return Result{Code: "unavailable"}
		}
		r.Ticket = rand.Text()
		m.grants[r.Ticket] = grant{digest, time.Now().Add(2 * time.Minute)}
		return r
	}
	if digest != g.digest || !time.Now().Before(g.until) || ctx.Err() != nil {
		return Result{Code: "changed"}
	}
	_, err = m.run(ctx, "--job-mode=fail", q.Action, "--", q.Name)
	after, e := m.inspect(ctx, q.Name)
	if e != nil || after["Id"] != q.Name || after["LoadState"] != "loaded" || after["Job"] != "" || after["proof"] != p["proof"] || after["NeedDaemonReload"] != "no" {
		return Result{Code: "unknown"}
	}
	a := describe(q.Name, after)
	r.Detail = &a
	same := a.Active == d.Active && a.Sub == d.Sub && after["InvocationID"] == p["InvocationID"]
	ok := a.Boot == d.Boot
	switch q.Action {
	case "enable":
		ok = same && a.Boot == "enabled"
	case "disable":
		ok = same && a.Boot == "disabled"
	case "reset-failed", "stop":
		ok = ok && a.Active == "inactive"
	case "reload":
		ok = ok && same && after["ReloadResult"] == "success"
	case "restart", "start":
		ok = ok && a.Active == "active" && after["InvocationID"] != "" && after["InvocationID"] != p["InvocationID"]
	}
	if err != nil || !ok {
		r.Code = "partial"
		if same && a.Boot == d.Boot {
			r.Code = "failed"
			if err == nil {
				r.Code = "unknown"
			}
		}
	}
	if q.Action == "stop" && r.Code == "ok" && a.Sub == "dead" {
		r.StopStamp = after["StateChangeTimestampMonotonic"]
	}
	return r
}

var core = regexp.MustCompile(`^(qishu|dbus|systemd|user@|init|udev|kmod|polkit|rescue|emergency|getty|serial-getty|logind|apparmor|auditd|lvm|mdadm|cryptsetup|zfs|zpool|multipath|local-fs|mountall|halt|reboot|poweroff|shutdown|hwclock|console-setup|keyboard-setup|procps|modprobe|plymouth|rc-local)`)
var links = strings.Fields("Requires Wants Requisite BindsTo BoundBy RequiredBy RequisiteOf PartOf ConsistsOf Conflicts ConflictedBy OnFailure OnSuccess PropagatesReloadTo PropagatesStopTo StopPropagatedFrom Upholds UpheldBy TriggeredBy Triggers WantedBy")

func describe(name string, p evidence) Detail {
	d := Detail{Unit: Unit{name, p["ActiveState"], p["SubState"], p["UnitFileState"]}, Critical: Critical(name), Actions: []string{}, Dependencies: []string{}}
	unsafe := false
	for _, key := range links {
		for _, dep := range strings.Fields(p[key]) {
			d.Dependencies = append(d.Dependencies, key+"="+dep)
			switch {
			case key == "Requires" && (dep == "sysinit.target" || dep == "system.slice"):
			case key == "Conflicts" && dep == "shutdown.target":
			case key == "WantedBy" && dep == "multi-user.target":
			default:
				unsafe = true
			}
		}
	}
	switch {
	case p["task"] == "yes":
		d.Reason = "task"
	case core.MatchString(name) && name != "systemd-networkd.service" && name != "systemd-resolved.service":
		d.Reason = "protected"
	case p["Id"] != name || p["Names"] != name || p["LoadState"] != "loaded" || p["NeedDaemonReload"] != "no" || p["Job"] != "" || p["proof"] == "" || !slices.Contains([]string{"enabled", "disabled", "static"}, d.Boot) || !slices.Contains([]string{"active", "failed", "inactive"}, d.Active):
		d.Reason = "unsupported"
	case unsafe:
		d.Reason = "dependency"
	default:
		if d.Active == "failed" {
			d.Actions = append(d.Actions, "reset-failed")
		}
		if d.Active == "active" {
			if p["CanStop"] == "yes" {
				d.Actions = append(d.Actions, "stop")
			}
			if p["CanStart"] == "yes" && p["CanStop"] == "yes" {
				d.Actions = append(d.Actions, "restart")
			}
			if p["CanReload"] == "yes" {
				d.Actions = append(d.Actions, "reload")
			}
		} else if p["CanStart"] == "yes" {
			d.Actions = append(d.Actions, "start")
		}
		if p["install"] == "yes" && d.Boot == "disabled" {
			d.Actions = append(d.Actions, "enable")
		} else if p["install"] == "yes" && d.Boot == "enabled" {
			d.Actions = append(d.Actions, "disable")
		} else {
			d.Reason = "boot"
		}
	}
	return d
}
