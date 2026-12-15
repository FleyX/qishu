package processes

import (
	"encoding/json/v2"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

type fake struct {
	dead, closed bool
	signals      []unix.Signal
}

func (h *fake) close() { h.closed = true }
func (h *fake) send(s unix.Signal) error {
	h.signals = append(h.signals, s)
	h.dead = s == unix.SIGKILL
	return nil
}
func (h *fake) exited(int) (bool, error) { return h.dead, nil }

func TestIdentityAndForce(t *testing.T) {
	for _, mode := range []string{"exit", "missing", "reuse", "owner", "expired", "protected", "direct", "force"} {
		t.Run(mode, func(t *testing.T) {
			h := &fake{}
			id := strings.Repeat("b", 64)
			r := Row{Detail: &Detail{PID: 42, Start: 500, Identity: id, Allowed: true}}
			m := Native()
			m.read = func(int) Row { return r }
			m.open = func(int) (handle, error) { return h, nil }
			f := Frame{Owner: id, Admin: true, Query: Request{Action: "terminate", PID: 42, Start: 500, Identity: id}}
			apply := func(code string) Result {
				t.Helper()
				res := m.Apply(t.Context(), f)
				if res.Code != code {
					t.Fatalf("%+v want %s", res, code)
				}
				return res
			}
			f.Query.Ticket = apply("ok").Ticket
			f.Query.Confirmed = true
			switch mode {
			case "missing":
				r = Row{}
			case "exit":
				h.dead = true
			case "reuse":
				r.Start++
			case "protected":
				r.Allowed = false
			case "expired":
				g := m.grants[f.Query.Ticket]
				g.until = time.Now()
				m.grants[f.Query.Ticket] = g
			case "owner":
				f.Owner = strings.Repeat("a", 64)
			case "direct", "force":
				if mode == "force" {
					f.Query.Ticket = apply("running").Ticket
					if !slices.Equal(h.signals, []unix.Signal{unix.SIGTERM}) {
						t.Fatal(h)
					}
				}
				f.Query.Action = "force"
				apply("unsafe")
				f.Target = f.Query.Label()
				if mode == "force" {
					apply("ok")
				}
			}
			apply("changed")
			apply("changed")
			if !h.closed || mode != "force" && len(h.signals) > 0 || mode == "force" && !slices.Equal(h.signals, []unix.Signal{unix.SIGTERM, unix.SIGKILL}) {
				t.Fatal(h)
			}
		})
	}
}
func TestProcSummaryAndProtection(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(root+"/42", 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(root+"/"+name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("uptime", "2 5")
	write("42/status", "Uid: 1000 1000 1000 1000\nCapPrm:\t0000000000000000\n")
	write("42/exe", "")
	for _, tc := range []struct {
		name, group, flags string
		allowed            bool
	}{
		{"a ) test", "0::/user.slice/user-1000.slice/session-1.scope", "0", true},
		{"worker", "0::/system.slice/ssh.service", "0", false},
		{"worker", "0::/user.slice/user-1000.slice/session-1.scope", "2097152", false},
		{"qishu", "0::/user.slice/user-1000.slice/session-1.scope", "0", false},
		{"worker", "", "0", false},
	} {
		write("42/stat", "42 ("+tc.name+") S 3 4 5 0 0 "+tc.flags+" 0 0 0 0 20 5 0 0 0 0 0 0 100 0 12")
		write("42/cgroup", tc.group)
		r := sample(root, 42, map[int]string{1000: "tester"}, 2, true)
		if r.Detail == nil || r.Allowed != tc.allowed || r.Name != tc.name {
			t.Fatal(r.Detail)
		}
		b, e := json.Marshal(list(t.Context(), root, nil))
		if e != nil || string(b) != `{"code":"ok","rows":[{"cpu":25,"rss":`+fmt.Sprint(12*os.Getpagesize())+`}]}` {
			t.Fatalf("%s %v", b, e)
		}
	}
	if err := os.Mkdir(root+"/43", 0700); err != nil {
		t.Fatal(err)
	}
	write("43/status", "Uid: 1000 1000 1000 1000\nCapPrm:\t0000000000000000\n")
	write("43/exe", "")
	group := "0::/user.slice/user-1000.slice/session-1.scope"
	write("43/cgroup", group)
	const suffix = ") S 3 4 5 0 0 0 0 0 0 0 20 5 0 0 0 0 0 0 100 0 12"
	write("43/stat", "43 (normal"+suffix)
	names := map[int]string{1000: "tester"}
	write("42/cgroup", group)
	for _, name := range []string{"", "  ", "cut\xe4\xb8"} {
		write("42/stat", "42 ("+name+suffix)
		out := list(t.Context(), root, names)
		if out.Code != "partial" || len(out.Rows) != 2 || out.Rows[0].Allowed || out.Rows[0].Identity != "" || out.Rows[0].Name != "" || out.Rows[1].PID != 43 || !out.Rows[1].Allowed {
			t.Fatal(out)
		}
	}
	write("42/cgroup", "\xff")
	if out := list(t.Context(), root, names); out.Code != "partial" || len(out.Rows) != 1 || out.Rows[0].PID != 43 {
		t.Fatal(out)
	}
	write("43/stat", "broken")
	write("42/stat", "broken")
	if list(t.Context(), root, map[int]string{}).Code != "unavailable" {
		t.Fatal("missing stat")
	}
}
