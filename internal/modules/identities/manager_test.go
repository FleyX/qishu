package identities

import (
	"context"
	"encoding/json/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

const passwd = "root:x:0:0::/root:/bin/bash\nalex:x:1001:1001::/home/alex:/bin/bash\nqishu:x:1003:1004::/home/qishu:/bin/bash\n"
const groups = "root:x:0:\nfamily:x:1001:\nphotos:x:1002:alex\nsudo:x:1003:\nruntime:x:1004:\n"

type fake struct {
	s             state
	writes        int
	timers        []string
	partial, lost bool
}

func (h *fake) read() (state, error) {
	if h.lost && h.writes > 0 {
		return state{}, unsafe
	}
	s := h.s
	s.Users = slices.Clone(s.Users)
	s.Groups = slices.Clone(s.Groups)
	return s, nil
}
func (h *fake) check(context.Context, Request) ([]string, string) { return h.timers, "" }
func (h *fake) change(_ context.Context, q Request) error {
	h.writes++
	switch q.Action {
	case "group":
		h.s.Groups = append(h.s.Groups, Group{Name: q.Name, ID: q.ID})
	case "user":
		h.s.Users = append(h.s.Users, User{Name: q.Name, ID: q.ID, Shell: shell(q), Primary: q.Primary, Extra: q.Extra})
	case "membership":
		h.s.Users[1].Primary = q.Primary
		if !h.partial {
			h.s.Users[1].Extra = q.Extra
		}
	}
	return nil
}
func (h *fake) verify(Request, User) (bool, bool) { return true, !h.partial }
func setup(t *testing.T) (*Manager, *fake, Frame) {
	t.Helper()
	s, e := parse(passwd, groups)
	if e != nil {
		t.Fatal(e)
	}
	h := &fake{s: s}
	return &Manager{host: h}, h, Frame{Owner: strings.Repeat("a", 64), Admin: true, Query: Request{Action: "membership", Name: "alex", ID: 1001, Primary: "photos", Extra: []string{"family"}}}
}
func TestInventory(t *testing.T) {
	m, _, f := setup(t)
	f.Query = Request{Action: "list"}
	r := m.Apply(t.Context(), f)
	if r.Users[1].Primary != "family" || !slices.Equal(r.Users[1].Extra, []string{"photos"}) || r.Users[0].Reason == "" || r.Users[2].Reason == "" || r.Groups[3].Reason == "" {
		t.Fatal(r.Inventory)
	}
	f.Admin = false
	b, e := json.Marshal(m.Apply(t.Context(), f))
	var out Result
	if e != nil || json.Unmarshal(b, &out) != nil || len(out.Users) != 3 || strings.Contains(string(b), "shell") || strings.Contains(string(b), "reason") || strings.Contains(string(b), "directory") {
		t.Fatal(string(b), e)
	}
}
func TestRetired(t *testing.T) {
	for _, kind := range []string{"group", "user"} {
		for _, manual := range []bool{true, false} {
			m, h, f := setup(t)
			h.s.retired = map[string]map[int]bool{kind: {1000: true}}
			f.Query = Request{Action: kind, Name: "backupreader"}
			if kind == "user" {
				f.Query.Primary = "family"
			}
			if manual {
				f.Query.ID = 1000
			}
			r := m.Apply(t.Context(), f)
			if r.Code != "preview" || r.Reuse != manual || manual != (r.ID == 1000) || h.writes != 0 {
				t.Fatal(r)
			}
			f.Query.Ticket = r.Ticket
			f.Target = f.Query.Name
			if out := m.Apply(t.Context(), f); out.Code != "ok" || h.writes != 1 {
				t.Fatal(out)
			}
			if m.Apply(t.Context(), f).Code != "conflict" || h.writes != 1 {
				t.Fatal("ticket reused")
			}
		}
	}
}
func TestMembership(t *testing.T) {
	for _, mode := range []string{"ok", "partial", "unknown", "expired", "changed", "target", "owner", "tasks", "reader", "parameters"} {
		t.Run(mode, func(t *testing.T) {
			m, h, f := setup(t)
			h.timers = []string{"photos.timer"}
			r := m.Apply(t.Context(), f)
			if r.Code != "preview" || !slices.Equal(r.Tasks, h.timers) || r.Previous != "family" || h.writes > 0 {
				t.Fatal(r)
			}
			f.Query.Ticket = r.Ticket
			f.Target = f.Query.Name
			switch mode {
			case "partial":
				h.partial = true
			case "unknown":
				h.lost = true
			case "expired":
				g := m.grants[r.Ticket]
				g.expires = time.Now()
				m.grants[r.Ticket] = g
			case "changed":
				h.s.revision[0]++
			case "target":
				f.Target = "other"
			case "owner":
				f.Owner = strings.Repeat("b", 64)
			case "tasks":
				h.timers = nil
			case "reader":
				f.Admin = false
			case "parameters":
				f.Query.Extra = nil
			}
			out := m.Apply(t.Context(), f)
			if mode == "partial" || mode == "unknown" || mode == "ok" {
				if out.Code != mode || h.writes != 1 {
					t.Fatal(out)
				}
				if mode == "partial" && (!slices.Equal(out.Missing, []string{"extra"}) || !slices.Equal(out.Applied, []string{"primary"})) {
					t.Fatal(out)
				}
			} else if h.writes != 0 || out.Code == "ok" {
				t.Fatal(out)
			}
		})
	}
}
func TestProtection(t *testing.T) {
	m, h, f := setup(t)
	for _, q := range []Request{
		{Action: "user", Name: "demo", Primary: "sudo"},
		{Action: "user", Name: "demo", Primary: "runtime"},
		{Action: "user", Name: "demo", Primary: "family", Extra: []string{"root"}},
		{Action: "group", Name: "qishu"},
		{Action: "group", Name: "qishu-sync"},
		{Action: "user", Name: "qishu-sync", Primary: "family"},
		{Action: "group", Name: "wheel"},
		{Action: "group", Name: "demo", ID: 1001},
		{Action: "membership", Name: "qishu", ID: 1003, Primary: "photos"},
		{Action: "membership", Name: "alex", ID: 1002, Primary: "photos"},
		{Action: "user", Name: "../test", Primary: "family"},
	} {
		f.Query = q
		if m.Apply(t.Context(), f).Code == "preview" {
			t.Fatal(q)
		}
	}
	h.s, _ = parse(passwd+"conflict:x:1001:1001::/home/conflict:/bin/bash\n", groups)
	f.Query = Request{Action: "group", Name: "demo"}
	if m.Apply(t.Context(), f).Code != "conflict" {
		t.Fatal("duplicate identity")
	}
}
