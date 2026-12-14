// Package identities 核对本地 Linux 身份。面板授权只由 Web 提供，操作基线只由 Helper 持有。
package identities

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"regexp"
	"slices"
	"sync"
	"time"
)

type User struct {
	PasswordState string   `json:"passwordState,omitempty"`
	Name          string   `json:"name"`
	ID            int      `json:"id"`
	GID           int      `json:"gid"`
	Primary       string   `json:"primary"`
	Extra         []string `json:"extra"`
	Reason        string   `json:"reason,omitempty"`
	Shell         string   `json:"shell,omitempty"`
	Directory     string   `json:"directory,omitempty"`
	Samba         string   `json:"samba,omitempty"`
}
type Group struct {
	Name    string   `json:"name"`
	ID      int      `json:"id"`
	Members []string `json:"members"`
	Reason  string   `json:"reason,omitempty"`
}
type Inventory struct {
	Users  []User  `json:"users"`
	Groups []Group `json:"groups"`
}
type Request struct {
	LinuxPassword string   `json:"linuxPassword,omitempty"`
	SambaPassword string   `json:"sambaPassword,omitempty"`
	Action        string   `json:"action"`
	Name          string   `json:"name,omitempty"`
	ID            int      `json:"id,omitempty"`
	Primary       string   `json:"primary,omitempty"`
	Extra         []string `json:"extra,omitempty"`
	Login         bool     `json:"login,omitempty"`
	Home          bool     `json:"home,omitempty"`
	Ticket        string   `json:"ticket,omitempty"`
}
type Frame struct {
	Owner  string  `json:"owner"`
	Admin  bool    `json:"admin"`
	Target string  `json:"target"`
	Query  Request `json:"query"`
}
type Result struct {
	Samba string `json:"samba,omitempty"`
	*Inventory
	Code          string   `json:"code"`
	Ticket        string   `json:"ticket,omitempty"`
	ID            int      `json:"id,omitempty"`
	Reuse         bool     `json:"reuse,omitempty"`
	Tasks         []string `json:"tasks,omitempty"`
	Previous      string   `json:"previous,omitempty"`
	PreviousExtra []string `json:"previousExtra,omitempty"`
	Applied       []string `json:"applied,omitempty"`
	Missing       []string `json:"missing,omitempty"`
}

var validName = regexp.MustCompile("^[a-z_][a-z0-9_-]{0,30}$")
var sessionKey = regexp.MustCompile("^[a-f0-9]{64}$")

func ordinary(id int) bool { return id >= 1000 && id <= 60000 }
func (q Request) Valid() bool {
	if q.LinuxPassword != "" && q.Action != "resetPassword" {
		return false
	}
	if q.samba() {
		return q.validSamba()
	}
	if q.SambaPassword != "" {
		return false
	}
	if q.Action == "list" {
		return q.Name == "" && q.ID == 0 && q.Primary == "" && len(q.Extra) == 0 && !q.Login && !q.Home && q.Ticket == ""
	}
	if !validName.MatchString(q.Name) || (q.ID != 0 && !ordinary(q.ID)) || (q.Ticket != "" && len(q.Ticket) != 26) {
		return false
	}
	if q.accessAction() {
		return ordinary(q.ID) && q.Primary == "" && len(q.Extra) == 0 && !q.Home && !q.Login && (q.Action != "resetPassword" || validPassword(q.LinuxPassword))
	}
	if q.Action == "group" {
		return q.Primary == "" && len(q.Extra) == 0 && !q.Home && !q.Login
	}
	if q.Action != "user" && !(q.Action == "membership" && ordinary(q.ID) && !q.Login && !q.Home) {
		return false
	}
	if !validName.MatchString(q.Primary) || len(q.Extra) > 128 {
		return false
	}
	for i, g := range q.Extra {
		if !validName.MatchString(g) || g == q.Primary || slices.Contains(q.Extra[:i], g) {
			return false
		}
	}
	return true
}
func (f Frame) Valid() bool {
	q := f.Query
	return sessionKey.MatchString(f.Owner) && q.Valid() && (f.Admin || q.Action == "list") && ((q.Ticket == "" && f.Target == "") || (q.Ticket != "" && f.Target == q.Name))
}

type state struct {
	Inventory
	passwords map[string][32]byte
	retired   map[string]map[int]bool
	revision  [32]byte
	conflict  bool
}
type backend interface {
	read() (state, error)
	check(context.Context, Request) ([]string, string)
	change(context.Context, Request) error
	verify(Request, User) (bool, bool)
}
type grant struct {
	owner   string
	expires time.Time
	digest  [32]byte
}
type Manager struct {
	mu     sync.Mutex
	grants map[string]grant
	host   backend
	samba  sambaBackend
}

func Native() *Manager                   { return &Manager{host: local{}, samba: nativeSamba{}} }
func (user User) matches(q Request) bool { return user.Name == q.Name && user.ID == q.ID }
func (s state) plan(q *Request) Result {
	if s.conflict {
		return Result{Code: "conflict"}
	}
	if q.accessAction() {
		return s.accessPlan(*q)
	}
	r := Result{Code: "preview"}
	if q.samba() {
		for _, u := range s.Users {
			if u.matches(*q) {
				if u.Reason != "" {
					return Result{Code: "protected"}
				}
				r.ID = q.ID
				return r
			}
		}
		return Result{Code: "conflict"}
	}
	occupied := map[int]bool{}
	if q.Action == "group" {
		for _, g := range s.Groups {
			if g.Name == q.Name {
				return Result{Code: "occupied"}
			}
			occupied[g.ID] = true
		}
		for _, u := range s.Users {
			occupied[u.GID] = true
		}
	} else {
		found := false
		for _, u := range s.Users {
			occupied[u.ID] = true
			if u.Name != q.Name {
				continue
			}
			if q.Action == "user" {
				return Result{Code: "occupied"}
			}
			if !u.matches(*q) {
				return Result{Code: "conflict"}
			}
			if u.Reason != "" {
				return Result{Code: "protected"}
			}
			r.Previous = u.Primary
			r.PreviousExtra = u.Extra
			found = true
		}
		if q.Action == "membership" && !found {
			return Result{Code: "conflict"}
		}
		for _, name := range append(slices.Clone(q.Extra), q.Primary) {
			if !slices.ContainsFunc(s.Groups, func(g Group) bool { return g.Name == name && g.Reason == "" }) {
				return Result{Code: "protected"}
			}
		}
	}
	if q.Action != "membership" {
		if reason(q.Name, 1000) != "" {
			return Result{Code: "protected"}
		}
		retired := s.retired[q.Action]
		if q.ID == 0 {
			for q.ID = 1000; ordinary(q.ID) && (occupied[q.ID] || retired[q.ID]); q.ID++ {
			}
		}
		if !ordinary(q.ID) || occupied[q.ID] {
			return Result{Code: "occupied"}
		}
		r.Reuse = retired[q.ID]
	}
	r.ID = q.ID
	return r
}
func (m *Manager) Apply(ctx context.Context, f Frame) Result {
	if !f.Valid() {
		return Result{Code: "protected"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil {
		return Result{Code: "unavailable"}
	}
	q := f.Query
	g := m.grants[q.Ticket]
	if q.Ticket != "" {
		if g.owner != f.Owner || !time.Now().Before(g.expires) {
			return Result{Code: "conflict"}
		}
		delete(m.grants, q.Ticket)
	}
	s, e := m.host.read()
	if e != nil {
		return Result{Code: "unavailable"}
	}
	if q.Action == "list" {
		if f.Admin && m.samba != nil {
			m.sambaInventory(ctx, s.Users)
		}
		if !f.Admin {
			for i := range s.Users {
				u := &s.Users[i]
				u.Samba = ""
				u.Reason = ""
				u.PasswordState = ""
				u.Directory = ""
				u.Shell = ""
			}
			for i := range s.Groups {
				s.Groups[i].Reason = ""
			}
		}
		return Result{Code: "ok", Inventory: &s.Inventory}
	}
	original := q
	original.SambaPassword = ""
	q.Ticket = ""
	original.Ticket = ""
	r := s.plan(&q)
	if r.Code != "preview" {
		return r
	}
	var before sambaRecord
	if q.samba() {
		if m.samba == nil {
			return Result{Code: "unavailable"}
		}
		records, e := m.samba.read(ctx, Request{Name: q.Name})
		if e != nil {
			return Result{Code: "unavailable"}
		}
		before = records.lookup(q.Name)
		r.Samba = before.State
		if !q.allowedSamba(before.State) {
			return Result{Code: "conflict"}
		}
	} else {
		tasks, problem := m.host.check(ctx, q)
		if problem != "" {
			return Result{Code: problem, Tasks: tasks}
		}
		r.Tasks = tasks
	}
	b, _ := json.Marshal([]any{original, s.revision, r, before.Revision})
	digest := sha256.Sum256(b)
	if f.Query.Ticket == "" {
		if m.grants == nil {
			m.grants = make(map[string]grant)
		}
		for k, v := range m.grants {
			if !time.Now().Before(v.expires) {
				delete(m.grants, k)
			}
		}
		if len(m.grants) >= 256 {
			return Result{Code: "unavailable"}
		}
		r.Ticket = rand.Text()
		m.grants[r.Ticket] = grant{f.Owner, time.Now().Add(2 * time.Minute), digest}
		return r
	}
	// 任务查询可耗时数秒，签发后的身份变化和等待期间过期都使确认失效。
	fresh, e := m.host.read()
	if e != nil || fresh.revision != s.revision || g.digest != digest || !time.Now().Before(g.expires) || ctx.Err() != nil {
		return Result{Code: "conflict"}
	}
	if q.samba() {
		return m.changeSamba(ctx, q, before, s.revision)
	}
	changeErr := m.host.change(ctx, q)
	after, e := m.host.read()
	if e != nil || after.conflict {
		return Result{Code: "unknown"}
	}
	if q.accessAction() {
		return accessOutcome(q, r, after, fresh.passwords[q.Name], changeErr)
	}
	return m.outcome(q, r, after, changeErr)
}
func (m *Manager) outcome(q Request, r Result, s state, err error) Result {
	if q.Action == "group" {
		r.check("group", slices.ContainsFunc(s.Groups, func(g Group) bool { return g.Name == q.Name && g.ID == q.ID && len(g.Members) == 0 }))
	} else {
		var actual User
		for _, u := range s.Users {
			if u.matches(q) {
				actual = u
			}
		}
		if q.Action == "user" {
			r.check("user", actual.Name != "")
			locked, home := m.host.verify(q, actual)
			r.check("locked", locked)
			r.check("shell", actual.Shell == shell(q))
			r.check("directory", home)
		} else if actual.Name == "" {
			return Result{Code: "unknown"}
		}
		if q.Action == "user" || q.Primary != r.Previous || actual.Primary != q.Primary {
			r.check("primary", actual.Primary == q.Primary)
		}
		if q.Action == "user" || !same(q.Extra, r.PreviousExtra) || !same(q.Extra, actual.Extra) {
			r.check("extra", actual.Name != "" && same(q.Extra, actual.Extra))
		}
	}
	return r.finish(err)
}
func (r *Result) check(k string, ok bool) {
	if ok {
		r.Applied = append(r.Applied, k)
	} else {
		r.Missing = append(r.Missing, k)
	}
}
func (r Result) finish(err error) Result {
	switch {
	case len(r.Missing) == 0 && err == nil:
		r.Code = "ok"
	case len(r.Missing) == 0:
		r.Code = "unknown"
	case len(r.Applied) == 0:
		r.Code = "failed"
	default:
		r.Code = "partial"
	}
	return r
}
func same(a, b []string) bool {
	a = slices.Sorted(slices.Values(a))
	b = slices.Sorted(slices.Values(b))
	return slices.Equal(a, b)
}
