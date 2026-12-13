package auth

import (
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/database/schema"
	"testing"
	"time"
)

func fixture(t *testing.T) (*Service, *time.Time) {
	t.Helper()
	db, err := database.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := New(db, config.Config{IdleSeconds: 7200, LifetimeSeconds: 604800, FailureLimit: 5})
	now := time.Unix(1800000000, 0)
	s.now = func() time.Time { return now }
	if err = s.Admin(t.Context(), "test", "synthetic", false); err != nil {
		t.Fatal(err)
	}
	return s, &now
}

func TestSessions(t *testing.T) {
	s, _ := fixture(t)
	ctx := t.Context()
	if s.Admin(ctx, "other", "synthetic", false) == nil {
		t.Fatal("duplicate init")
	}
	login := func(password string) string {
		t.Helper()
		v, err := s.Login(ctx, "test", password, "ip")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	revoked := func(tokens ...string) {
		t.Helper()
		for _, v := range tokens {
			if _, err := s.Observe(ctx, v, false); err != Unauthorized {
				t.Fatal("subscription survived", err)
			}
			if _, err := s.Current(ctx, v); err != Unauthorized {
				t.Fatal("session survived", err)
			}
		}
	}
	a, b := login("synthetic"), login("synthetic")
	if err := s.Logout(ctx, a); err != nil {
		t.Fatal(err)
	}
	revoked(a)
	c := login("synthetic")
	if err := s.Change(ctx, b, "wrong", "replacement", "ip"); err != Denied {
		t.Fatal(err)
	}
	if err := s.Change(ctx, b, "synthetic", "replacement", "ip"); err != nil {
		t.Fatal(err)
	}
	revoked(b, c)
	if _, err := s.Login(ctx, "test", "synthetic", "ip"); err != Denied {
		t.Fatal(err)
	}
	a, b = login("replacement"), login("replacement")
	q := schema.New(s.db)
	before, _ := q.ActiveAccount(ctx, "test")
	if err := s.Admin(ctx, "test", "replacement", true); err != nil {
		t.Fatal(err)
	}
	after, _ := q.ActiveAccount(ctx, "test")
	if before.PasswordHash == after.PasswordHash || after.PasswordHash == "replacement" {
		t.Fatal("password salt")
	}
	revoked(a, b)
	login("replacement")
}

func TestExpiration(t *testing.T) {
	s, now := fixture(t)
	ctx := t.Context()
	for _, tc := range []struct{ idle, total int }{{7200, 604800}, {4, 10}} {
		s.policy.IdleSeconds = tc.idle
		s.policy.LifetimeSeconds = tc.total
		a, err := s.Login(ctx, "test", "synthetic", "ip")
		if err != nil {
			t.Fatal(err)
		}
		b, err := s.Login(ctx, "test", "synthetic", "ip")
		if err != nil {
			t.Fatal(err)
		}
		for elapsed := tc.idle / 2; elapsed <= tc.total; elapsed += tc.idle / 2 {
			*now = now.Add(time.Duration(tc.idle/2) * time.Second)
			if elapsed == tc.idle {
				if _, err = s.Current(ctx, a); err != Unauthorized {
					t.Fatal("idle", err)
				}
			}
			_, err = s.Current(ctx, b)
			if elapsed == tc.total && err != Unauthorized || elapsed < tc.total && err != nil {
				t.Fatal(elapsed, err)
			}
		}
	}
}

func TestLimits(t *testing.T) {
	s, now := fixture(t)
	attempt := func(name, source, password string, want error) {
		t.Helper()
		if _, err := s.Login(t.Context(), name, password, source); err != want {
			t.Fatalf("got %v want %v", err, want)
		}
	}
	for range 5 {
		attempt("test", "one", "bad", Denied)
	}
	attempt("test", "two", "synthetic", Limited)
	attempt("other", "one", "bad", Limited)
	*now = now.Add(time.Second)
	attempt("test", "one", "bad", Denied)
	*now = now.Add(time.Second)
	attempt("test", "two", "synthetic", Limited)
	*now = now.Add(time.Second)
	attempt("test", "one", "synthetic", nil)
	s.policy.FailureLimit = 1
	attempt("test", "one", "bad", Denied)
	attempt("test", "two", "synthetic", Limited)
}

func TestFailedRevocationRollsBackPassword(t *testing.T) {
	s, _ := fixture(t)
	ctx := t.Context()
	token, err := s.Login(ctx, "test", "synthetic", "ip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("CREATE TEMP TRIGGER fail BEFORE DELETE ON sessions BEGIN SELECT RAISE(ABORT, 'test'); END"); err != nil {
		t.Fatal(err)
	}
	if s.Admin(ctx, "test", "replacement", true) == nil {
		t.Fatal("reset succeeded")
	}
	if _, err = s.Current(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Login(ctx, "test", "synthetic", "ip"); err != nil {
		t.Fatal(err)
	}
}

func TestExpirySurvivesRestart(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	now := time.Unix(1800000000, 0)
	var s *Service
	restart := func(idle, total int) {
		t.Helper()
		if s != nil {
			if err := s.db.Close(); err != nil {
				t.Fatal(err)
			}
		}
		db, err := database.Open(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		s = New(db, config.Config{IdleSeconds: idle, LifetimeSeconds: total, FailureLimit: 5})
		s.now = func() time.Time { return now }
		if err = s.ApplyPolicy(ctx); err != nil {
			t.Fatal(err)
		}
	}
	restart(10, 20)
	t.Cleanup(func() { s.db.Close() })
	if err := s.Admin(ctx, "test", "synthetic", false); err != nil {
		t.Fatal(err)
	}
	login := func() string {
		t.Helper()
		token, err := s.Login(ctx, "test", "synthetic", "ip")
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	check := func(token string, want error) {
		t.Helper()
		if _, err := s.Current(ctx, token); err != want {
			t.Fatalf("got %v want %v", err, want)
		}
	}
	idle, total := login(), login()
	restart(60, 90)
	now = now.Add(9 * time.Second)
	check(total, nil)
	now = now.Add(time.Second)
	check(idle, Unauthorized)
	now = now.Add(8 * time.Second)
	check(total, nil)
	now = now.Add(2 * time.Second)
	check(total, Unauthorized)
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM sessions").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}

	seen, quiet, active := login(), login(), login()
	restart(3, 5)
	now = now.Add(2 * time.Second)
	check(active, nil)
	now = now.Add(time.Second)
	check(seen, Unauthorized)
	restart(60, 90)
	check(seen, Unauthorized)
	check(quiet, Unauthorized)
	check(active, nil)
	now = now.Add(2 * time.Second)
	check(active, Unauthorized)
}
