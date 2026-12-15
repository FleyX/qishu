package config

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestSettingsBoundaries(t *testing.T) {
	path, _ := fixture(t, `{}`)
	c, err := Load()
	must(t, err)
	check := func(want bool) {
		t.Helper()
		s, err := c.Settings()
		must(t, err)
		if s.Writable != want {
			t.Fatal("writable", s.Writable)
		}
	}
	check(true)
	for _, data := range []string{`{"unknown":"private"}`, `{"listen":"127.0.0.1:9999"}`, `{"historyLimit":101}`, `{"historyLimit":0}`} {
		must(t, os.WriteFile(path, []byte(data), 0600))
		check(false)
	}
	must(t, os.WriteFile(path, []byte("{}"), 0600))
	must(t, os.Chmod(path, 0400))
	check(false)
	must(t, os.Chmod(path, 0600))
	must(t, os.Chmod(filepath.Dir(path), 0500))
	check(false)
	must(t, os.Chmod(filepath.Dir(path), 0700))
	if _, err := exec.LookPath("setfacl"); err == nil {
		must(t, exec.Command("setfacl", "-m", "u:0:r--,m::---", path).Run())
		check(false)
	}
}

func TestSettingsRollback(t *testing.T) {
	path, state := fixture(t, `{"idleSeconds":300}`)
	c, err := Load()
	must(t, err)
	s, err := c.Settings()
	must(t, err)
	p := c.Policy()
	p.IdleSeconds = 200
	fault := errors.New("fault")
	if err = s.Save(c, p, func(Config) error { return fault }); err != fault || !matches(path, s.raw) {
		t.Fatal("rollback", err)
	}
	external := []byte(`{"idleSeconds":100}`)
	err = s.Save(c, p, func(Config) error { must(t, os.WriteFile(path, external, 0600)); return fault })
	if err != Recovery || !matches(path, external) || !matches(filepath.Join(state, "settings.pending"), s.raw) {
		t.Fatal("unsafe rollback", err)
	}
	s, err = c.Settings()
	if err != Recovery || s.Writable {
		t.Fatal("pending")
	}
}

func TestHistoryRetention(t *testing.T) {
	path, _ := fixture(t, `{"mode":"native","trustedNetworks":["192.0.2.0/24"]}`)
	c, err := Load()
	must(t, err)
	for i := 1; i <= 22; i++ {
		s, err := c.Settings()
		must(t, err)
		if len(s.History) != min(i-1, 20) {
			t.Fatal(len(s.History))
		}
		p := s.Policy
		p.FailureLimit = i
		if i == 22 {
			p.HistoryLimit = 1
		}
		must(t, s.Save(c, p, func(actual Config) error { c = actual; return nil }))
	}
	s, err := c.Settings()
	must(t, err)
	if len(s.History) != 1 || s.History[0].Policy.FailureLimit != 21 || c.TrustedNetworks[0].String() != "192.0.2.0/24" {
		t.Fatal("retention")
	}
	must(t, os.WriteFile(path, []byte("{}"), 0600))
	if err = s.Save(c, s.Policy, func(Config) error { t.Fatal("commit"); return nil }); err != Conflict {
		t.Fatal(err)
	}
}

func TestRestoreHistory(t *testing.T) {
	fixture(t, `{"historyLimit":1}`)
	t.Setenv("QISHU_LISTEN", "127.0.0.1:7380")
	c, err := Load()
	must(t, err)
	stage, old := t.TempDir(), t.TempDir()
	must(t, os.Chmod(stage, 0700))
	if _, err := c.PrepareRestore(stage, old, c); err == nil {
		t.Fatal("missing config")
	}
	must(t, os.WriteFile(filepath.Join(stage, "config.json"), []byte(`{"historyLimit":1}`), 0600))
	const policy = `"createdAt":1,"policy":{"idleSeconds":10,"lifetimeSeconds":100,"failureLimit":4,"historyLimit":10}`
	for _, input := range []string{
		`[]`, `[{"id":"ABCDEFGHIJ",` + policy + `},{"id":"ABCDEFGHIK",` + policy + `}]`,
		`[{"id":"ABCDEFGHIJ",` + policy + `,"access":{"listen":"invalid","trustedNetworks":[],"trustedProxies":[]}}]`,
	} {
		must(t, os.WriteFile(filepath.Join(stage, "settings-history.json"), []byte(input), 0600))
		if _, err := c.PrepareRestore(stage, old, c); err == nil {
			t.Fatal(input)
		}
		must(t, os.WriteFile(filepath.Join(c.DataDir, "settings-history.json"), []byte(input), 0600))
		if _, _, err := c.BackupSettings(); err == nil {
			t.Fatal("backup accepted invalid history", input)
		}
		must(t, os.Remove(filepath.Join(c.DataDir, "settings-history.json")))
	}
}
