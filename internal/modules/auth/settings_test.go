package auth

import (
	"bytes"
	"os"
	"path/filepath"
	"qishu/internal/config"
	"testing"
	"time"
)

func TestSettings(t *testing.T) {
	s, now := fixture(t)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.Chmod(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QISHU_CONFIG", path)
	t.Setenv("QISHU_MODE", "mock")
	t.Setenv("QISHU_LISTEN", "")
	t.Setenv("QISHU_DATA_DIR", filepath.Dir(path))
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("{}")
	var err error
	s.policy, err = config.Load()
	if err != nil {
		t.Fatal(err)
	}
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
	save := func(m SettingsChange, want error) {
		t.Helper()
		if _, err := s.SaveSettings(ctx, token, "ip", m); err != want {
			t.Fatalf("got %v want %v", err, want)
		}
	}
	v := get()
	p := v.Policy
	p.FailureLimit = 1
	p.IdleSeconds = 5
	m := SettingsChange{Revision: v.Revision, Policy: &p, Confirmed: true}
	write(`{"failureLimit":7}`)
	save(m, config.Conflict)
	m.Overwrite = get().Revision
	write(`{"failureLimit":8}`)
	save(m, config.Conflict)
	m.Overwrite = get().Revision
	results := make(chan error, 2)
	for range 2 {
		go func() { _, err := s.SaveSettings(ctx, token, "ip", m); results <- err }()
	}
	first, second := <-results, <-results
	if !(first == nil && second == config.Conflict || first == config.Conflict && second == nil) {
		t.Fatal(first, second)
	}
	if _, err = s.Login(ctx, "other", "bad", "ip2"); err != Denied {
		t.Fatal(err)
	}
	if _, err = s.Login(ctx, "other", "bad", "ip2"); err != Limited {
		t.Fatal(err)
	}
	v = get()
	if v.Policy != p || len(v.History) != 1 || v.History[0].Policy.FailureLimit != 8 {
		t.Fatal("backup")
	}
	r := SettingsChange{Revision: v.Revision, Restore: v.History[0].ID, Policy: &v.History[0].Policy, Confirmed: true}
	save(r, Confirmation)
	r.ConfirmVersion = r.Restore
	r.Password = "bad"
	save(r, Denied)
	r.Password = "synthetic"
	save(r, Limited)
	*now = now.Add(time.Second)
	history := filepath.Join(s.policy.DataDir, "settings-history.json")
	raw, err := os.ReadFile(history)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(raw, []byte(`"failureLimit":8`), []byte(`"failureLimit":9`), 1)
	if err = os.WriteFile(history, changed, 0600); err != nil {
		t.Fatal(err)
	}
	save(r, config.Conflict)
	r.Overwrite = get().Revision
	save(r, config.Conflict)
	r.Revision, r.Overwrite = r.Overwrite, ""
	save(r, config.Conflict)
	if err = os.Remove(history); err != nil {
		t.Fatal(err)
	}
	r.Revision = get().Revision
	save(r, config.Conflict)
	if get().Policy != p {
		t.Fatal("stale restore applied")
	}
	if err = os.WriteFile(history, raw, 0600); err != nil {
		t.Fatal(err)
	}
	r.Revision = get().Revision
	save(r, nil)
	if get().Policy.FailureLimit != 8 {
		t.Fatal("restore")
	}
	events, err := s.Audit(ctx, token, 0)
	if err != nil || events[0].Action != "restoreSettings" || events[0].Target != r.Restore || events[0].Result != "success" {
		t.Fatal("audit", err)
	}
	*now = now.Add(5 * time.Second)
	if _, err = s.Current(ctx, token); err != Unauthorized {
		t.Fatal("revived", err)
	}
}

func TestSettingsRefreshDoesNotExtendIdle(t *testing.T) {
	s, now := fixture(t)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s.policy.DataDir = dir
	t.Setenv("QISHU_MODE", "mock")
	t.Setenv("QISHU_CONFIG", "")
	t.Setenv("QISHU_DATA_DIR", dir)
	token := signedIn(t, s, "test")
	*now = now.Add(119 * time.Minute)
	if _, err := s.Settings(t.Context(), token); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Minute)
	if _, err := s.Settings(t.Context(), token); err != Unauthorized {
		t.Fatal("refresh extended idle timeout", err)
	}
}
