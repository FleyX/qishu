package auth

import (
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
)

func TestKeyChangeReauth(t *testing.T) {
	s, _ := fixture(t)
	token := signedIn(t, s, "test")
	id := strings.Repeat("1", 64)
	q := zfs.KeyChange{Name: "tank/data", Mode: "load", Ticket: id, Confirmed: true, AllowWake: true}
	m := KeyChangeRequest{Change: q, Passphrase: "synthetic-key", Password: "synthetic", ConfirmName: "sda"}
	for i, want := range []error{Confirmation, Denied, nil} {
		if i == 1 {
			m.ConfirmName = "tank/data"
			m.Password = "wrong"
		}
		if i == 2 {
			m.Password = "synthetic"
		}
		r, e := s.ManageKeys(t.Context(), token, "ip", m)
		if e != want || e == nil && r.Code != "unavailable" {
			t.Fatal(e, r)
		}
	}
	var count int
	if e := s.db.QueryRow("SELECT count(*) FROM audit_events WHERE action='manageKeys' AND result='denied' AND target=?", "load tank/data").Scan(&count); e != nil || count != 2 {
		t.Fatal(e, count)
	}

	if err := s.db.QueryRow("SELECT count(*) FROM audit_events WHERE target LIKE '%synthetic%' OR result LIKE '%synthetic%'").Scan(&count); err != nil || count != 0 {
		t.Fatal("audit")
	}
	if _, err := s.db.Exec("UPDATE accounts SET role='reader'"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ManageKeys(t.Context(), token, "ip", m); err != Forbidden {
		t.Fatal(err)
	}
}
