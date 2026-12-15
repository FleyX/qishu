package auth

import (
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
)

func TestUpgradeReauthentication(t *testing.T) {
	s, _ := fixture(t)
	token := signedIn(t, s, "test")
	m := TransferRequest{Transfer: zfs.Transfer{Mode: "upgrade", Name: "demo", ID: "9", Ticket: strings.Repeat("a", 64), Confirmed: true, AllowWake: true}}
	for _, tc := range []struct {
		name, password string
		want           error
	}{{"other", "synthetic", Confirmation}, {"demo", "", Confirmation}, {"demo", "wrong", Denied}, {"demo", "synthetic", nil}} {
		m.Password, m.ConfirmName = tc.password, tc.name
		r, e := s.TransferPool(t.Context(), token, "ip", m)
		if e != tc.want || e == nil && r.Code != "unavailable" {
			t.Fatal(r, e)
		}
	}
	m.Mode = "export"
	if _, e := s.TransferPool(t.Context(), token, "ip", m); e != Invalid {
		t.Fatal(e)
	}
	m.Mode = "upgrade"
	if _, e := s.db.Exec("UPDATE accounts SET role='reader'"); e != nil {
		t.Fatal(e)
	}
	if _, e := s.TransferPool(t.Context(), token, "ip", m); e != Forbidden {
		t.Fatal(e)
	}
	var count int
	if e := s.db.QueryRow("SELECT count(*) FROM audit_events WHERE action='upgradePool' AND result='denied' AND target='upgrade demo 9'").Scan(&count); e != nil || count != 3 {
		t.Fatal(count, e)
	}
}
