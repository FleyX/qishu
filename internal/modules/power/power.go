package power

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"sync"
	"time"
)

type Request struct {
	At        int64  `json:"at,omitempty"`
	PlanID    string `json:"planId,omitempty"`
	Action    string `json:"action"`
	Host      string `json:"host,omitempty"`
	Boot      string `json:"boot,omitempty"`
	Ticket    string `json:"ticket,omitempty"`
	Confirmed bool   `json:"confirmed,omitempty"`
}
type Frame struct {
	Admin  bool    `json:"admin"`
	Owner  string  `json:"owner"`
	Query  Request `json:"query"`
	Target string  `json:"target,omitempty"`
}

var digest = regexp.MustCompile("^[a-f0-9]{64}$")
var hostname = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9.-]{0,63}$")

func (f Frame) Valid() bool {
	q := f.Query
	if !f.Admin || !digest.MatchString(f.Owner) {
		return false
	}
	switch q.Action {
	case "status", "poweroff", "reboot":
		if q.At != 0 || q.PlanID != "" {
			return false
		}
	case "scheduleReboot", "schedulePoweroff":
		if q.At <= 0 || q.PlanID != "" {
			return false
		}
	case "cancelPlan":
		if !digest.MatchString(q.PlanID) || q.At != 0 {
			return false
		}
	default:
		return false
	}
	if q.Ticket == "" {
		return q == (Request{Action: q.Action, At: q.At, PlanID: q.PlanID}) && f.Target == ""
	}
	return q.Action != "status" && q.Confirmed && hostname.MatchString(q.Host) && q.Host == f.Target && digest.MatchString(q.Boot) && digest.MatchString(q.Ticket)
}

type Impact map[string]*[]string
type Last struct {
	Action   string `json:"action"`
	At       int64  `json:"at"`
	Result   string `json:"result"`
	Evidence string `json:"evidence"`
}
type Result struct {
	Plan       *Plan  `json:"plan,omitempty"`
	External   *Plan  `json:"external,omitempty"`
	Unverified bool   `json:"unverified,omitempty"`
	Code       string `json:"code"`
	Host       string `json:"host,omitempty"`
	Boot       string `json:"boot,omitempty"`
	Ticket     string `json:"ticket,omitempty"`
	Impact     Impact `json:"impact,omitempty"`
	Last       *Last  `json:"last,omitempty"`
}
type grant struct {
	previous Plan
	frame    Frame
	scope    [32]byte
	until    time.Time
}
type Manager struct {
	schedule *scheduler
	mu       sync.Mutex
	tickets  map[string]grant
	identity func() (string, string)
	inspect  func(context.Context) Impact
	execute  func(context.Context, string) string
}

func (m *Manager) Apply(ctx context.Context, f Frame) Result {
	if !f.Valid() {
		return Result{Code: "expired"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	q := f.Query
	g, ok := m.tickets[q.Ticket]
	delete(m.tickets, q.Ticket)
	for k, v := range m.tickets {
		if !time.Now().Before(v.until) {
			delete(m.tickets, k)
		}
	}
	if q.Confirmed && (!ok || g.frame != f || !time.Now().Before(g.until)) {
		return Result{Code: "expired"}
	}
	host, boot := m.identity()
	if !hostname.MatchString(host) || !digest.MatchString(boot) || ctx.Err() != nil {
		return Result{Code: "unavailable"}
	}
	if q.Action == "status" {
		r := Result{Code: "status", Host: host, Boot: boot}
		if m.schedule != nil {
			m.schedule.status(ctx, &r)
		}
		return r
	}
	var plan *Plan
	var previous Plan
	if q.At != 0 || q.PlanID != "" {
		if m.schedule == nil {
			return Result{Code: "unavailable"}
		}
		var code string
		plan, previous, code = m.schedule.preview(ctx, q, boot)
		if code != "" {
			return Result{Code: code}
		}
	}
	impact := m.inspect(ctx)
	b, err := json.Marshal(impact)
	h, id := m.identity()
	if err != nil || impact == nil || len(b) > 200<<10 || h != host || id != boot || ctx.Err() != nil {
		return Result{Code: "unavailable"}
	}
	scope := sha256.Sum256(b)
	if q.Confirmed {
		if q.Host != host || q.Boot != boot || scope != g.scope || !time.Now().Before(g.until) {
			return Result{Code: "expired"}
		}
		if plan != nil {
			code := m.schedule.commit(ctx, q, host, boot, impact, g.until, g.previous, plan)
			if code != "scheduled" && code != "cancelled" {
				return Result{Code: code}
			}
			return Result{Code: code, Plan: plan}
		}
		return Result{Code: m.execute(ctx, q.Action)}
	}
	if len(m.tickets) >= 256 {
		return Result{Code: "unavailable"}
	}
	var nonce [32]byte
	rand.Read(nonce[:])
	ticket := fmt.Sprintf("%x", nonce)
	if m.tickets == nil {
		m.tickets = make(map[string]grant)
	}
	f.Target = host
	f.Query.Host, f.Query.Boot, f.Query.Ticket, f.Query.Confirmed = host, boot, ticket, true
	m.tickets[ticket] = grant{previous, f, scope, time.Now().Add(2 * time.Minute)}
	return Result{Code: "preview", Host: host, Boot: boot, Ticket: ticket, Impact: impact, Plan: plan}
}
