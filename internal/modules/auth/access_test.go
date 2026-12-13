package auth

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"qishu/internal/config"
)

func TestAccessTrial(t *testing.T) {
	s, _ := fixture(t)
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if os.Chmod(dir, 0700) != nil || os.WriteFile(path, []byte(`{"listen":"127.0.0.1:7380"}`), 0600) != nil {
		t.Fatal("fixture")
	}
	t.Setenv("QISHU_CONFIG", path)
	t.Setenv("QISHU_DATA_DIR", dir)
	t.Setenv("QISHU_MODE", "native")
	t.Setenv("QISHU_LISTEN", "")
	c, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	s.policy = c
	token, err := s.Login(ctx, "test", "synthetic", "ip")
	if err != nil {
		t.Fatal(err)
	}
	get := func() config.Settings {
		t.Helper()
		v, err := s.Settings(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := get()
	access := c.Access()
	access.Listen = "127.0.0.1:8380"
	m := SettingsChange{Policy: &v.Policy, Revision: v.Revision, Access: access, Confirmed: true, Password: "synthetic"}
	if _, err = s.SaveSettings(ctx, token, "ip", m); err != Confirmation {
		t.Fatal(err)
	}
	m.ConfirmListen = access.Listen
	fail := false
	reverted := make(chan string, 2)
	s.SwitchAccess = func(next config.Config, id string) error {
		if id == "" {
			reverted <- next.Listen
			if fail {
				return config.Recovery
			}
		}
		return nil
	}
	defer s.StopSettings()
	p, err := s.SaveSettings(ctx, token, "ip", m)
	if err != nil || p.Seconds != 120 || get().Writable || get().Pending.ID != p.ID {
		t.Fatal(err)
	}
	if _, err = s.SaveSettings(ctx, token, "ip", m); err != config.Conflict {
		t.Fatal(err)
	}
	if err = s.ConfirmAccess(ctx, token, p.ID); err != config.Conflict {
		t.Fatal(err)
	}
	newCtx := Listener(ctx, p.ID)
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- s.ConfirmAccess(newCtx, token, p.ID) }()
	}
	a, b := <-results, <-results
	if !(a == nil && b == config.Conflict || b == nil && a == config.Conflict) {
		t.Fatal(a, b)
	}
	v = get()
	h := v.History[0]
	if !h.Access.Equal(c.Access()) || !v.Access.Equal(access) {
		t.Fatal("history")
	}
	m = SettingsChange{Revision: v.Revision, Policy: &h.Policy, Restore: h.ID, ConfirmVersion: h.ID, Confirmed: true, Password: "synthetic"}
	if _, err = s.SaveSettings(ctx, token, "ip", m); err != config.Conflict {
		t.Fatal(err)
	}
	m.Access = h.Access
	for _, failure := range []bool{false, true} {
		fail = failure
		p, err = s.SaveSettings(ctx, token, "ip", m)
		if err != nil || !p.Access.Equal(c.Access()) {
			t.Fatal(err)
		}
		original, err := config.Load()
		if err != nil || original.Listen != access.Listen {
			t.Fatal("restart lost original")
		}
		s.mu.Lock()
		s.trial.deadline = time.Now()
		s.trial.timer.Reset(time.Millisecond * 5)
		s.mu.Unlock()
		if err = s.ConfirmAccess(Listener(ctx, p.ID), token, p.ID); err != config.Conflict {
			t.Fatal(err)
		}
		select {
		case addr := <-reverted:
			if addr != access.Listen {
				t.Fatal(addr)
			}
		case <-time.After(time.Second):
			t.Fatal("timeout")
		}
		if get().Pending != nil || get().Revision != v.Revision {
			t.Fatal("unexpected change")
		}
		events, err := s.Audit(ctx, token, 0)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, e := range events {
			if e.Action == "rollbackAccess" {
				found = e.Target == h.ID && (e.Result == "failed") == fail
				break
			}
		}
		if !found {
			t.Fatal("rollback audit")
		}
	}
}
