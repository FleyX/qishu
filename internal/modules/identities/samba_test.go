package identities

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

type testSamba struct {
	current sambaRecords
	changed sambaRecords
	writes  int
}

func (h *testSamba) read(context.Context, Request) (sambaRecords, error) {
	if h.current == nil {
		return nil, unsafe
	}
	return h.current, nil
}
func (h *testSamba) change(context.Context, Request, string) error {
	h.writes++
	h.current = h.changed
	return nil
}

func TestSambaAuthorization(t *testing.T) {
	for _, mode := range []string{"ok", "expired", "stale", "otherOwner", "swapped", "protected", "unexpected", "reader", "unknown", "missing", "wrongUID", "changedUID", "wrongPassword", "lost", "changedFlag"} {
		t.Run(mode, func(t *testing.T) {
			m, host, f := setup(t)
			db := &testSamba{current: sambaRecords{"alex": {State: "disabled", Revision: "before"}}, changed: sambaRecords{"alex": {State: "disabled", Matches: true}}}
			m.samba = db
			f.Query = Request{Action: "sambaPassword", ID: 1001, Name: "alex"}
			r := m.Apply(t.Context(), f)
			if r.Code != "preview" || r.Samba != "disabled" || r.Ticket == "" || db.writes > 0 {
				t.Fatal(r)
			}
			f.Target = "alex"
			f.Query.Ticket = r.Ticket
			f.Query.SambaPassword = "synthetic-samba"
			want := ""
			switch mode {
			case "expired":
				g := m.grants[r.Ticket]
				g.expires = time.Now()
				m.grants[r.Ticket] = g
			case "stale":
				db.current["alex"] = sambaRecord{State: "disabled", Revision: "changed"}
			case "otherOwner":
				f.Owner = strings.Repeat("b", 64)
			case "swapped":
				f.Query.Action = "sambaDelete"
				f.Query.SambaPassword = ""
			case "protected":
				host.s.Users[1].Reason = "system"
			case "unexpected":
				f.Query.Login = true
			case "reader":
				f.Admin = false
			case "unknown":
				db.current = nil
			case "missing":
				f.Query.SambaPassword = ""
			case "wrongUID":
				f.Query.ID = 1002
			case "changedUID":
				host.s.Users[1].ID++
			case "wrongPassword":
				db.changed["alex"] = sambaRecord{State: "disabled"}
				want = "failed"
			case "lost":
				db.changed = nil
				want = "unknown"
			case "changedFlag":
				db.changed["alex"] = sambaRecord{State: "enabled", Matches: true}
				want = "partial"
			case "ok":
				want = "ok"
			}
			out := m.Apply(t.Context(), f)
			if want == "" {
				if db.writes > 0 || out.Code == "ok" {
					t.Fatal(out)
				}
				return
			}
			if out.Code != want || db.writes != 1 || host.writes != 0 {
				t.Fatal(out)
			}
			if mode == "changedFlag" && (!slices.Equal(out.Missing, []string{"sambaState"}) || !slices.Equal(out.Applied, []string{"sambaPassword"})) {
				t.Fatal(out)
			}
			if m.Apply(t.Context(), f).Code != "conflict" || db.writes != 1 {
				t.Fatal("reused ticket")
			}
		})
	}
}
func TestSambaInventory(t *testing.T) {
	m, _, f := setup(t)
	db := &testSamba{}
	m.samba = db
	f.Query = Request{Action: "list"}
	if r := m.Apply(t.Context(), f); r.Users[1].Samba != "unknown" {
		t.Fatal(r)
	}
	db.current = sambaRecords{}
	if r := m.Apply(t.Context(), f); r.Users[1].Samba != "absent" {
		t.Fatal(r)
	}
	db.current["alex"] = sambaRecord{State: "enabled", Revision: "secret"}
	if r := m.Apply(t.Context(), f); r.Users[1].Samba != "enabled" {
		t.Fatal(r)
	}
	f.Admin = false
	b, _ := json.Marshal(m.Apply(t.Context(), f))
	if strings.Contains(string(b), "samba") || strings.Contains(string(b), "secret") {
		t.Fatal("sensitive inventory")
	}
}
func TestSambaParameters(t *testing.T) {
	q := Request{Action: "sambaCreate", Name: "alex", ID: 1001, Ticket: strings.Repeat("x", 26)}
	for _, p := range []string{"", "short", "synthetic\n", "synthetic\r", "synthetic\x00", strings.Repeat("a", 129)} {
		q.SambaPassword = p
		if q.Valid() {
			t.Fatal("accepted unsafe password")
		}
	}
	q.SambaPassword = "synthetic"
	if !q.Valid() {
		t.Fatal("rejected password")
	}
	q.Ticket = ""
	if q.Valid() {
		t.Fatal("password at preview")
	}
	q.Action = "list"
	q.ID = 0
	q.Name = ""
	if q.Valid() {
		t.Fatal("password in inventory")
	}
}
