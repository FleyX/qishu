package auth

import (
	"qishu/internal/database/schema"
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
	"time"
)

func TestPoolCreationReauth(t *testing.T) {
	s, _ := fixture(t)
	token := signedIn(t, s, "test")
	id := strings.Repeat("1", 64)
	q := zfs.PoolCreation{Name: "tank", Groups: []zfs.PoolGroup{{Kind: "single", Members: []zfs.PoolDisk{{Name: "sda", Target: id}}}}, Ticket: id, Confirmed: true, AllowWake: true}
	m := PoolCreationRequest{Change: q, Password: "synthetic", ConfirmName: "sda"}
	for i, want := range []error{Confirmation, Denied, nil} {
		if i == 1 {
			m.ConfirmName = "tank"
			m.Password = "wrong"
		}
		if i == 2 {
			m.Password = "synthetic"
		}
		r, e := s.CreatePool(t.Context(), token, "ip", m)
		if e != want || e == nil && r.Code != "unavailable" {
			t.Fatal(e, r)
		}
	}
	var count int
	if e := s.db.QueryRow("SELECT count(*) FROM audit_events WHERE action='createPool' AND result='denied' AND target=?", q.Intent()).Scan(&count); e != nil || count != 2 {
		t.Fatal(e, count)
	}
}

func TestPoolApprovalAfterInspection(t *testing.T) {
	for _, scenario := range []string{"active", "logout", "expired", "demoted"} {
		t.Run(scenario, func(t *testing.T) {
			s, now := fixture(t)
			token := signedIn(t, s, "test")
			ctx := t.Context()
			a, err := s.account(ctx, schema.New(s.db), token)
			if err != nil {
				t.Fatal(err)
			}
			approve := s.poolApproval(token, a.ID)
			ready, resume := make(chan struct{}), make(chan struct{})
			result := make(chan time.Time, 1)
			go func() {
				close(ready)
				select {
				case <-resume:
					result <- approve(ctx)
				case <-ctx.Done():
				}
			}()
			<-ready
			switch scenario {
			case "logout":
				err = s.Logout(ctx, token)
			case "expired":
				*now = now.Add(2 * time.Hour)
			case "demoted":
				_, err = s.db.Exec("UPDATE accounts SET role='reader' WHERE id=?", a.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			close(resume)
			expiry := <-result
			if scenario == "active" {
				if !expiry.Equal(now.Add(2 * time.Hour)) {
					t.Fatal(expiry)
				}
			} else if !expiry.IsZero() {
				t.Fatal(expiry)
			}
		})
	}
}

func TestExpansionConfirmation(t *testing.T) {
	s, _ := fixture(t)
	token := signedIn(t, s, "test")
	ctx := t.Context()
	id := strings.Repeat("1", 64)
	check := id + ".0.100." + id
	q := zfs.PoolCreation{Mode: "convert", Name: "tank", PoolID: "12", Vdev: "20", Check: check, AllowWake: true, Confirmed: true, Ticket: id, Groups: []zfs.PoolGroup{{Kind: "single", Members: []zfs.PoolDisk{{Name: "sda", Target: id}}}}}
	for _, tc := range []struct {
		name, password string
		want           error
	}{{"tan", "synthetic", Confirmation}, {"tank", "wrong", Denied}, {"tank", "synthetic", nil}} {
		r, e := s.CreatePool(ctx, token, "ip", PoolCreationRequest{Change: q, ConfirmName: tc.name, Password: tc.password})
		if e != tc.want || e == nil && r.Code != "unavailable" {
			t.Fatal(r, e)
		}
	}
	db := schema.New(s.db)
	if err := s.record(ctx, db, event{"test", "expansionEvidence", "tank 12"}, check); err != nil {
		t.Fatal(err)
	}
	if got, err := db.ExpansionEvidence(ctx, "tank 12"); err != nil || got != check {
		t.Fatal(err)
	}
	rows, err := s.Audit(ctx, token, 0)
	if err != nil || len(rows) == 0 || rows[0].Result != "recorded" {
		t.Fatal(err, rows)
	}
}
