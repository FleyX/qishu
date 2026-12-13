package auth

import (
	"qishu/internal/database/schema"
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
)

func TestReplacementReauth(t *testing.T) {
	s, _ := fixture(t)
	token := signedIn(t, s, "test")
	id := strings.Repeat("1", 64)
	q := zfs.Replacement{Pool: "tank", Position: "data.0.0", Member: "42", PoolID: "12", Target: id, Revision: id, Ticket: id, Confirmed: true, AllowWake: true}
	m := ReplacementRequest{Change: q, Password: "synthetic", ConfirmName: "tank"}
	for i, want := range []error{Confirmation, Denied, nil} {
		if i == 1 {
			m.ConfirmName = "tank/data.0.0/42"
			m.Password = "wrong"
		}
		if i == 2 {
			m.Password = "synthetic"
		}
		r, e := s.Replace(t.Context(), token, "ip", m)
		if e != want || e == nil && r.Code != "unavailable" {
			t.Fatal(e, r)
		}
	}
	var count int
	if e := s.db.QueryRow("SELECT count(*) FROM audit_events WHERE action='replaceDisk' AND result='denied' AND target=?", "tank data.0.0 "+id+" 12 42").Scan(&count); e != nil || count != 2 {
		t.Fatal(e, count)
	}
}

func TestLatestReplacementIgnoresRejectedRetry(t *testing.T) {
	s, _ := fixture(t)
	ctx := t.Context()
	db := schema.New(s.db)
	for _, row := range [][2]string{{"tank first", "pending"}, {"tank first", "accepted"}, {"tank retry", "pending"}, {"tank retry", "changed"}, {"tank2 other", "pending"}} {
		if e := s.record(ctx, db, event{"test", "replaceDisk", row[0]}, row[1]); e != nil {
			t.Fatal(e)
		}
	}
	got, e := db.LatestReplacement(ctx, "tank ")
	if e != nil || got.Target != "tank first" {
		t.Fatal(got, e)
	}
}

func TestReplacementAuditKeepsPrivateEvidence(t *testing.T) {
	s, _ := fixture(t)
	ctx := t.Context()
	token := signedIn(t, s, "test")
	db := schema.New(s.db)
	const target = "tank data.0.0.0 fingerprint 11 33 ref"
	proof := "1780000000/44/" + strings.Repeat("a", 64)
	for _, row := range [][2]string{{"replaceDisk", "pending"}, {"replacementEvidence", proof}, {"replaceDisk", "accepted"}} {
		if err := s.record(ctx, db, event{"test", row[0], target}, row[1]); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.Audit(ctx, token, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, r := range rows {
		if r.Result == proof {
			t.Fatal("private proof in public audit")
		}
		if r.Action == "replacementEvidence" {
			seen = r.Result == "recorded"
		}
	}
	if !seen {
		t.Fatal("missing public evidence event")
	}
	latest, err := db.LatestReplacement(ctx, "tank ")
	if err != nil || latest.Target != target {
		t.Fatal(err)
	}
	got, err := db.ReplacementEvidence(ctx, latest.Target)
	if err != nil || got != proof {
		t.Fatal("recovery evidence changed", err)
	}
}
