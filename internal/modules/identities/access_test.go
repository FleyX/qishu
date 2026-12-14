package identities

import (
	"context"
	"encoding/json/v2"
	"os"
	"qishu/internal/modules/shares"
	"slices"
	"strings"
	"testing"
)

type accessHost struct {
	*fake
	blocker string
}

func (h *accessHost) check(context.Context, Request) ([]string, string) { return h.timers, h.blocker }
func (h *accessHost) change(_ context.Context, q Request) error {
	h.writes++
	switch q.Action {
	case "enableLogin", "disableLogin":
		h.s.Users[1].Shell = shell(Request{Login: q.Action == "enableLogin"})
	case "lockPassword":
		h.s.loadPasswords("alex:!$6$demo:1:0:99999:7:::\n")
	case "unlockPassword":
		h.s.loadPasswords("alex:$6$demo:1:0:99999:7:::\n")
	case "resetPassword":
		h.s.loadPasswords("alex:$6$changed:1:0:99999:7:::\n")
	case "deleteUser":
		h.s.retired = map[string]map[int]bool{"user": {q.ID: true}}
		if h.partial {
			return unsafe
		}
		h.s.Users = slices.Delete(h.s.Users, 1, 2)
		h.s.Groups[2].Members = nil
	case "deleteGroup":
		h.s.retired = map[string]map[int]bool{"group": {q.ID: true}}
		h.s.Groups = h.s.Groups[:len(h.s.Groups)-1]
	}
	return nil
}
func accessSetup(t *testing.T) (*Manager, *accessHost, Frame) {
	m, h, f := setup(t)
	host := &accessHost{fake: h}
	m.host = host
	h.s.loadPasswords("alex:$6$demo:1:0:99999:7:::\n")
	f.Query = Request{Name: "alex", ID: 1001}
	return m, host, f
}
func TestAccessCycle(t *testing.T) {
	m, h, f := accessSetup(t)
	for _, action := range []string{"lockPassword", "unlockPassword", "disableLogin", "enableLogin", "resetPassword"} {
		q := f
		q.Query.Action = action
		if action == "resetPassword" {
			q.Query.LinuxPassword = "synthetic-password"
		}
		r := m.Apply(t.Context(), q)
		if r.Code != "preview" {
			t.Fatal(action, r)
		}
		q.Query.Ticket = r.Ticket
		q.Target = "alex"
		out := m.Apply(t.Context(), q)
		b, _ := json.Marshal(out)
		if out.Code != "ok" || len(out.Applied) == 0 || strings.Contains(string(b), "synthetic-password") {
			t.Fatal(action, out)
		}
	}
	if h.writes != 5 {
		t.Fatal(h.writes)
	}
	f.Query = Request{Action: "list"}
	f.Admin = false
	b, _ := json.Marshal(m.Apply(t.Context(), f))
	if strings.Contains(string(b), "passwordState") || strings.Contains(string(b), "$6$") {
		t.Fatal(string(b))
	}
}
func TestAccessRefusal(t *testing.T) {
	m, h, f := accessSetup(t)
	f.Query.Action = "resetPassword"
	for _, p := range []string{"", "short", "a:12345678", "12345678\nroot:password", strings.Repeat("x", 129)} {
		f.Query.LinuxPassword = p
		if f.Valid() {
			t.Fatal("unsafe input")
		}
	}
	f.Query.LinuxPassword = "synthetic-password"
	f.Query.Ticket = m.Apply(t.Context(), f).Ticket
	f.Target = "alex"
	f.Query.LinuxPassword = "different-password"
	if m.Apply(t.Context(), f).Code != "conflict" || h.writes != 0 {
		t.Fatal("preview changed")
	}
	f.Query = Request{Name: "alex", Action: "unlockPassword", ID: 1001}
	f.Target = ""
	for _, p := range []string{"!", "!!", "*", "!*", "", "!bad"} {
		h.s.loadPasswords("alex:" + p + ":1:0:99999:7:::\n")
		if m.Apply(t.Context(), f).Code == "preview" {
			t.Fatal("unlocked unusable password")
		}
	}
}
func TestDeleteGuards(t *testing.T) {
	m, h, f := accessSetup(t)
	for _, g := range h.s.Groups[1:3] {
		f.Query = Request{Name: g.Name, ID: g.ID, Action: "deleteGroup"}
		if m.Apply(t.Context(), f).Code != "members" {
			t.Fatal(g)
		}
	}
	for _, q := range []Request{{Name: "alex", ID: 1001, Action: "deleteUser"}, {Name: "family", ID: 1001, Action: "deleteGroup"}} {
		for _, refs := range []shares.References{{}, {Complete: true, Users: []string{"alex"}, Groups: []string{"family"}}, {Complete: true, UIDs: []uint32{1001}, GIDs: []uint32{1001}}} {
			if shareProblem(q, refs) == "" {
				t.Fatal("unsafe deletion")
			}
		}
		if shareProblem(q, shares.References{Complete: true}) != "" {
			t.Fatal("no reference")
		}
	}
	f.Query = Request{Name: "alex", ID: 1001, Action: "deleteUser"}
	for _, reason := range []string{"taskInUse", "shareInUse", "unverified", "sambaCheck"} {
		h.blocker = ""
		q := f
		q.Query.Ticket = m.Apply(t.Context(), q).Ticket
		q.Target = "alex"
		h.blocker = reason
		if m.Apply(t.Context(), q).Code != reason || h.writes != 0 {
			t.Fatal(reason)
		}
	}
	h.s.Groups = append(h.s.Groups, Group{Name: "alex", ID: 1005})
	if m.Apply(t.Context(), f).Code != "sameGroup" {
		t.Fatal("implicit group removal")
	}
}
func TestRetirementAndLostResult(t *testing.T) {
	for _, kind := range []string{"group", "user"} {
		m, h, f := accessSetup(t)
		f.Query.Action = "deleteUser"
		if kind == "group" {
			h.s.Groups = append(h.s.Groups, Group{Name: "demo", ID: 1000})
			f.Query = Request{Name: "demo", ID: 1000, Action: "deleteGroup"}
		}
		f.Query.Ticket = m.Apply(t.Context(), f).Ticket
		f.Target = f.Query.Name
		if out := m.Apply(t.Context(), f); out.Code != "ok" || !slices.Equal(out.Applied, []string{"retired", "removed"}) {
			t.Fatal(out)
		}
		create := Request{Action: kind, Name: "newname"}
		if kind == "user" {
			create.Primary = "family"
			h.s.retired[kind][1000] = true
		}
		if p := h.s.plan(&create); p.Code != "preview" || p.ID <= f.Query.ID {
			t.Fatal(p)
		}
		create.ID = f.Query.ID
		if p := h.s.plan(&create); !p.Reuse {
			t.Fatal(p)
		}
		create.ID = h.s.Users[1].ID
		if kind == "group" {
			create.ID = 1001
		}
		if p := h.s.plan(&create); p.Code != "occupied" {
			t.Fatal(p)
		}
	}
	m, h, f := accessSetup(t)
	f.Query.Action = "deleteUser"
	f.Query.Ticket = m.Apply(t.Context(), f).Ticket
	f.Target = "alex"
	h.partial = true
	h.lost = true
	if m.Apply(t.Context(), f).Code != "unknown" {
		t.Fatal("lost result")
	}
	h.lost = false
	out := m.Apply(t.Context(), Frame{Admin: true, Owner: f.Owner, Query: Request{Action: "list"}})
	if out.Code != "ok" || out.Users[1].Name != "alex" || h.writes != 1 {
		t.Fatal(out)
	}
}
func TestReservationFile(t *testing.T) {
	root := t.TempDir() + "/store"
	if err := reserve(root, map[string]map[int]bool{"group": {1004: true}}, "user", 1001); err != nil {
		t.Fatal(err)
	}
	b, e := os.ReadFile(root + "/retired.json")
	var data map[string][]int
	if e != nil || json.Unmarshal(b, &data) != nil || !slices.Equal(data["group"], []int{1004}) || !slices.Equal(data["user"], []int{1001}) {
		t.Fatal("reservation lost")
	}
}
