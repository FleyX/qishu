package auth

import (
	"qishu/internal/modules/disks"
	"strings"
	"testing"
)

func TestInitializationReauth(t *testing.T) {
	s, _ := fixture(t)
	token := signedIn(t, s, "test")
	id := strings.Repeat("1", 64)
	q := disks.Initialization{Name: "sda", Target: id, Ticket: id, Confirmed: true, AllowWake: true}
	m := InitializationRequest{Change: q, Password: "synthetic", ConfirmName: "tank"}
	for i, want := range []error{Confirmation, Denied, nil} {
		if i == 1 {
			m.ConfirmName = "sda"
			m.Password = "wrong"
		}
		if i == 2 {
			m.Password = "synthetic"
		}
		r, e := s.Initialize(t.Context(), token, "ip", m)
		if e != want || e == nil && r.Code != "unavailable" {
			t.Fatal(e, r)
		}
	}
	var count int
	if e := s.db.QueryRow("SELECT count(*) FROM audit_events WHERE action='initializeDisk' AND result='denied' AND target=?", "sda "+id).Scan(&count); e != nil || count != 2 {
		t.Fatal(e, count)
	}
}
