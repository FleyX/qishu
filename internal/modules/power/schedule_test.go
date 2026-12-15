package power

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func emptyImpact() Impact {
	a := Impact{}
	for _, k := range []string{"users", "tasks", "smb", "nfs", "backup", "storage", "replica", "scan", "processes"} {
		a[k] = rows(nil)
	}
	return a
}
func TestScheduleLifecycle(t *testing.T) {
	for _, want := range []string{"accepted", "added", "unverified", "missed", "crossBoot", "conflict", "cancelled", "replaced", "interleaved"} {
		t.Run(want, func(t *testing.T) {
			ctx := t.Context()
			now := time.Now()
			boot := strings.Repeat("a", 64)
			var external *Plan
			var calls, armed int
			s := &scheduler{dir: t.TempDir() + "/state", now: func() time.Time { return now }, external: func(context.Context) (*Plan, error) { return external, nil }, arm: func(context.Context, Plan) bool { armed++; return true }}
			a := emptyImpact()
			a["tasks"] = rows([]string{"task invocation-a"})
			m := Manager{schedule: s, identity: func() (string, string) { return "guest", boot }, inspect: func(context.Context) Impact { return a }, execute: func(_ context.Context, action string) string {
				if action != "reboot" {
					t.Fatal(action)
				}
				calls++
				return "accepted"
			}}
			apply := func(q Request) Result {
				return m.Apply(ctx, Frame{Admin: true, Owner: strings.Repeat("b", 64), Query: q, Target: q.Host})
			}
			preview := func(q Request) Request {
				r := apply(q)
				if r.Code != "preview" {
					t.Fatal(r)
				}
				q.Boot, q.Host, q.Ticket, q.Confirmed = r.Boot, r.Host, r.Ticket, true
				return q
			}
			q := Request{Action: "scheduleReboot", At: now.Unix() + 60}
			invalid := preview(q)
			invalid.At++
			if apply(invalid).Code != "expired" || armed != 0 {
				t.Fatal("changed date")
			}
			first, second := preview(q), preview(q)
			external = &Plan{Action: "poweroff"}
			if apply(first).Code != "conflict" || armed != 0 {
				t.Fatal("external conflict")
			}
			external = &Plan{Source: "logind", Action: "reboot", At: q.At + 5, State: "pending"}
			if apply(Request{Action: "cancelPlan", PlanID: strings.Repeat("d", 64)}).Code != "expired" || apply(Request{Action: "status"}).External.At != q.At+5 {
				t.Fatal("external replacement changed")
			}
			external = nil
			third := preview(q)
			later := preview(Request{Action: "scheduleReboot", At: q.At + 300})
			if apply(second).Code != "scheduled" || apply(second).Code != "expired" || apply(third).Code != "conflict" || armed != 1 {
				t.Fatal("duplicate")
			}
			status := func() *Plan { return apply(Request{Action: "status"}).Plan }
			id := status().ID
			if want == "interleaved" {
				// 新预约预览后，另一预约在对账与确认之间到点被阻断。
				now = time.Unix(q.At, 0)
				a["tasks"] = rows([]string{"new"})
				if m.due(ctx, id) != "added" {
					t.Fatal("expected block")
				}
				a["tasks"] = rows([]string{"task invocation-a"})
				if apply(later).Code != "expired" || status().ID != id || status().State != "added" || armed != 1 {
					t.Fatal("lost terminal state")
				}
				return
			}
			if want == "cancelled" || want == "replaced" {
				cancel := Request{Action: "cancelPlan", PlanID: id}
				one, two := preview(cancel), preview(cancel)
				if want == "cancelled" {
					external = &Plan{Source: "logind", Action: "reboot", At: q.At + 5}
				}
				if apply(one).Code != "cancelled" || status().State != "cancelled" {
					t.Fatal("cancel failed")
				}
				if want == "cancelled" && apply(Request{Action: "status"}).External.At != q.At+5 {
					t.Fatal("external changed")
				}
				if want == "replaced" {
					if apply(preview(q)).Code != "scheduled" || apply(two).Code != "expired" || status().ID == id || status().State != "pending" {
						t.Fatal("replacement cancelled")
					}
				}
				if m.due(ctx, id) != "stale" || calls != 0 {
					t.Fatal("cancelled plan ran")
				}
				return
			}
			now = time.Unix(q.At, 0)
			switch want {
			case "accepted":
				a["tasks"] = rows(nil)
			case "added":
				a["tasks"] = rows([]string{"task invocation-b"})
			case "unverified":
				a["nfs"] = nil
			case "missed":
				now = now.Add(window)
			case "crossBoot":
				boot = strings.Repeat("c", 64)
				want = "missed"
			case "conflict":
				external = &Plan{Action: "reboot"}
			}
			if got := m.due(ctx, id); got != want || status().State != want || m.due(ctx, id) != "stale" {
				t.Fatal(got, status())
			}
			if (want == "accepted" && calls != 1) || (want != "accepted" && calls != 0) {
				t.Fatal(calls)
			}
		})
	}
}

func TestLogindSchedule(t *testing.T) {
	for _, input := range []string{`(st) "" 18446744073709551615`, `(st) "" 0`} {
		if p, err := parseLogind([]byte(input)); p != nil || err != nil {
			t.Fatal(input)
		}
	}
	for _, input := range []string{"", `(st) "halt" 13000000`, `(st) "" 2000000`, `(st) "reboot" 0`} {
		if _, err := parseLogind([]byte(input)); err == nil {
			t.Fatal(input)
		}
	}
	p, err := parseLogind([]byte(`(st) "poweroff" 1797304701000000`))
	if err != nil || p.Source != "logind" || p.At != 1797304701 || p.Action != "poweroff" {
		t.Fatal(p, err)
	}
}

func TestPlanFileGuards(t *testing.T) {
	for _, kind := range []string{"hardlink", "symlink", "acl", "oversize"} {
		t.Run(kind, func(t *testing.T) {
			s := scheduler{dir: t.TempDir() + "/state", now: time.Now, external: func(context.Context) (*Plan, error) { return nil, nil }, arm: func(context.Context, Plan) bool { t.Fatal("armed"); return false }}
			id := strings.Repeat("a", 64)
			r := record{Plan: Plan{ID: id, Source: "qishu", Action: "reboot", At: 123}, Host: "guest", Boot: id, Impact: emptyImpact()}
			if err := os.Mkdir(s.dir, 0700); err != nil || !s.save(&r, "added") {
				t.Fatal(err)
			}
			path := s.dir + "/plan"
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "oversize":
				previous := r.Plan
				r.Impact["users"] = rows([]string{strings.Repeat("x", maxRecordSize)})
				if s.save(&r, "pending") {
					t.Fatal("oversize saved")
				}
				if code := s.commit(t.Context(), Request{Action: "scheduleReboot", At: time.Now().Unix() + 60}, "guest", id, r.Impact, time.Now().Add(time.Minute), previous, &Plan{}); code != "unavailable" {
					t.Fatal(code)
				}
			case "hardlink":
				err = os.Link(path, path+".other")
			case "symlink":
				if err = os.Rename(path, path+".other"); err == nil {
					err = os.Symlink(path+".other", path)
				}
			case "acl":
				if _, err := exec.LookPath("setfacl"); err != nil {
					t.Skip(err)
				}
				err = exec.Command("setfacl", "-m", "u:65534:---,m::---", path).Run()
			}
			if err != nil {
				t.Fatal(err)
			}
			if kind != "oversize" && (s.locked(func(*record) string { return "unsafe" }) != "unavailable" || s.save(&r, "pending")) {
				t.Fatal("unsafe plan accepted")
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != string(before) {
				t.Fatal("record changed")
			}
		})
	}
}
