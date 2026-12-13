package auth

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"qishu/internal/database/schema"
)

func signedIn(t *testing.T, s *Service, name string) string {
	t.Helper()
	token, err := s.Login(t.Context(), name, "synthetic", "loopback")
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestLastAdministrator(t *testing.T) {
	for _, action := range []string{"switch", "disable", "delete"} {
		t.Run(action, func(t *testing.T) {
			s, _ := fixture(t)
			ctx := t.Context()
			first := signedIn(t, s, "test")
			create := Mutation{Action: "create", Role: "admin", Username: "other", NewPassword: "synthetic", Password: "synthetic", Confirmed: true, ConfirmUsername: "other"}
			if err := s.Manage(ctx, first, "loopback", create); err != nil {
				t.Fatal(err)
			}
			tokens := map[string]string{"test": first, "other": signedIn(t, s, "other")}
			users, err := s.Accounts(ctx, first)
			if err != nil || len(users) != 2 {
				t.Fatal(err)
			}
			start := make(chan struct{})
			done := make(chan error, 2)
			for _, u := range users {
				go func() {
					<-start
					done <- s.Manage(ctx, tokens[u.Username], "loopback", Mutation{Action: action, ID: u.ID, Username: u.Username, Role: u.Role, Password: "synthetic", Confirmed: true, ConfirmUsername: u.Username})
				}()
			}
			close(start)
			a, b := <-done, <-done
			if !(a == LastAdmin && b == nil || b == LastAdmin && a == nil) {
				t.Fatal(a, b)
			}
			active := 0
			for name, token := range tokens {
				user, err := s.Current(ctx, token)
				if err == nil && user.Role == "admin" {
					active++
					signedIn(t, s, name)
				} else if err != Unauthorized {
					t.Fatal(err)
				}
			}
			if active != 1 {
				t.Fatal(active)
			}
		})
	}
}

func TestAccountRevocation(t *testing.T) {
	s, _ := fixture(t)
	ctx := t.Context()
	admin := signedIn(t, s, "test")
	create := Mutation{Action: "create", Role: "reader", Username: "other", NewPassword: "synthetic"}
	manage := func(m Mutation, want error) {
		t.Helper()
		if err := s.Manage(ctx, admin, "loopback", m); err != want {
			t.Fatalf("%s got %v want %v", m.Action, err, want)
		}
	}
	manage(create, nil)
	other, err := schema.New(s.db).AccountByName(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	m := Mutation{ID: other.ID, Role: "reader", Username: "other", Action: "switch", Confirmed: true, Password: "synthetic", ConfirmUsername: "test"}
	manage(m, Confirmation)
	m.ConfirmUsername = "other"
	for _, action := range []string{"switch", "disable", "delete"} {
		a, b := signedIn(t, s, "other"), signedIn(t, s, "other")
		m.Action = action
		m.Confirmed = false
		manage(m, Confirmation)
		m.Confirmed = true
		if action != "disable" {
			m.Password = ""
			manage(m, Confirmation)
			m.Password = "wrong"
			manage(m, Denied)
			m.Password = "synthetic"
		}
		manage(m, nil)
		for _, token := range []string{a, b} {
			if _, err := s.Observe(ctx, token, false); err != Unauthorized {
				t.Fatal("subscription survived", err)
			}
			if _, err := s.Current(ctx, token); err != Unauthorized {
				t.Fatal(err)
			}
		}
		if action == "switch" {
			m.Action = "delete"
			manage(m, Conflict)
			m.Role = "admin"
		} else {
			if _, err := s.Login(ctx, "other", "synthetic", "loopback"); err != Denied {
				t.Fatal(err)
			}
			if action == "disable" {
				m.Action = "enable"
				m.Password = ""
				manage(m, Confirmation)
				m.Password = "synthetic"
				manage(m, nil)
			}
		}
	}
	manage(m, Missing)
	manage(create, nil)
	m.Role = "reader"
	manage(m, Conflict)
}

func TestAuditFailure(t *testing.T) {
	s, _ := fixture(t)
	ctx := t.Context()
	token := signedIn(t, s, "test")
	var log bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(prev)
	if _, err := s.db.Exec("CREATE TEMP TRIGGER fail BEFORE INSERT ON audit_events BEGIN SELECT RAISE(ABORT, 'synthetic-secret'); END"); err != nil {
		t.Fatal(err)
	}
	if err := s.Manage(ctx, token, "loopback", Mutation{Action: "create", Role: "reader", Username: "other", NewPassword: "synthetic-secret"}); err == nil {
		t.Fatal("missing audit")
	}
	if rows, err := s.Accounts(ctx, token); err != nil || len(rows) != 1 {
		t.Fatal(err)
	}
	if log.Len() == 0 || strings.Contains(log.String(), "synthetic-secret") || strings.Contains(log.String(), token) {
		t.Fatal("audit fallback")
	}
}
