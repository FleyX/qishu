package app

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"filippo.io/age"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/backup"
	"qishu/internal/modules/monitor"
)

func TestPanelReset(t *testing.T) {
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	must(os.Chmod(dir, 0700))
	path := func(name string) string { return filepath.Join(dir, name) }
	read := func(p string) []byte { t.Helper(); b, e := os.ReadFile(p); must(e); return b }
	write := func(p, v string) { t.Helper(); must(os.WriteFile(p, []byte(v), 0600)) }
	cfg := filepath.Join(t.TempDir(), "panel.json")
	write(cfg, `{"mode":"native","failureLimit":14}`)
	t.Setenv("QISHU_CONFIG", cfg)
	t.Setenv("QISHU_DATA_DIR", dir)
	t.Setenv("QISHU_MODE", "")
	t.Setenv("QISHU_LISTEN", "")
	c, e := config.Load()
	must(e)
	db, e := database.Open(ctx, dir)
	must(e)
	service := auth.New(db, c)
	must(service.Admin(ctx, "owner", "synthetic", false))
	token, e := service.Login(ctx, "owner", "synthetic", "local")
	must(e)
	_, e = db.Exec(`INSERT INTO channels(kind,enabled,config) VALUES('smtp',1,'secret');
 INSERT INTO notifications VALUES(1,1,'notice','admin');
 INSERT INTO task_runs VALUES('timer','service','id',1,2,'ok',0,0);
 INSERT INTO dashboard_layouts SELECT id,'prefs' FROM accounts;`)
	must(e)
	write(path("settings-history.json"), `[{"id":"ABCDEFGHIJ","createdAt":1,"policy":{"idleSeconds":10,"lifetimeSeconds":100,"failureLimit":4,"historyLimit":10}}]`)
	old, e := certificate(dir, net.IPv4(127, 0, 0, 1))
	must(e)
	monitor.New("mock").StartHistory(dir)()
	id, e := age.GenerateX25519Identity()
	must(e)
	allow := func() error { return nil }
	must(backup.Activate(dir, id.Recipient().String(), allow))
	keep := map[string][]byte{}
	for _, n := range []string{"passwd", "samba", "retired.json", "system.timer", "script", "shares.conf", "user-data", "zfs-key", "protection-credentials", "independent.age", "unknown"} {
		write(path(n), "untouched-"+n)
		keep[n] = read(path(n))
	}
	must(backup.Create(ctx, c, db, id.Recipient().String(), nil, allow))
	list, e := backup.List(dir)
	must(e)
	file := list.Files[0]
	keep[file] = read(path(file))
	must(db.Close())
	dest := t.TempDir()
	must(os.Chmod(dest, 0700))
	t.Setenv("QISHU_BACKUP_DIR", dest)
	t.Setenv("QISHU_BACKUP_KEEP", "1")
	must(ScheduledBackup(ctx, c))
	scheduled, e := backup.List(dest)
	must(e)
	if len(scheduled.Files) != 1 {
		t.Fatal(scheduled.Files)
	}
	encrypted := filepath.Join(dest, scheduled.Files[0])
	ciphertext := read(encrypted)
	version, e := database.Check(ctx, dir)
	must(e)
	original := read(path("qishu.db"))
	for _, suffix := range []string{"bak", "rolled-back"} {
		write(path(fmt.Sprintf("qishu.db.v%d.123.%s", version, suffix)), string(original))
	}
	yes := func(string, int) bool { return true }
	reject := func(confirm func(string, int) bool) {
		t.Helper()
		if e := Reset(ctx, c, confirm); e == nil || !bytes.Equal(original, read(path("qishu.db"))) || !bytes.Contains(read(cfg), []byte("14")) || exists(dir, "reset.pending") {
			t.Fatal("unsafe reset", e)
		}
	}
	reject(func(string, int) bool { return false })
	attempted := false
	reject(func(string, int) bool {
		attempted = true
		if err := ScheduledBackup(ctx, c); err != errWebLock {
			t.Fatal(err)
		}
		return false
	})
	if !attempted {
		t.Fatal("confirmation skipped")
	}
	for _, name := range []string{"restore.pending", "restore-123-complete", "restore-234", "settings.pending", "qishu.db.v1.1.pending", "qishu.db.v1.2.bak", "metrics.db-wal", ".snapshot-1", ".https-2", "qishu.db.unknown"} {
		write(path(name), "untouched")
		reject(yes)
		if string(read(path(name))) != "untouched" {
			t.Fatal(name)
		}
		must(os.Remove(path(name)))
	}
	lock, e := lockState(dir, "web.lock", syscall.LOCK_SH)
	must(e)
	if err := Reset(ctx, c, yes); err != errWebLock {
		t.Fatal(err)
	}
	if !bytes.Equal(original, read(path("qishu.db"))) {
		t.Fatal("database changed")
	}
	must(lock.Close())
	lock, e = LockAdmin(dir)
	must(e)
	reject(yes)
	must(lock.Close())
	reject(func(string, int) bool { must(os.Remove(path("web.lock"))); write(path("web.lock"), ""); return true })
	must(os.Link(path("https.pem"), path("alias")))
	reject(yes)
	must(os.Remove(path("alias")))
	reject(func(string, int) bool {
		must(os.Rename(path("https.pem"), path("saved")))
		must(os.Symlink(path("saved"), path("https.pem")))
		return true
	})
	reject(yes)
	must(os.Rename(path("saved"), path("https.pem")))
	must(Reset(ctx, c, func(p string, n int) bool { return p == cfg && n == 7 }))
	for _, n := range []string{"qishu.db", "settings-history.json", "metrics.db", "https.pem", "backup.pub", "reset.pending"} {
		if exists(dir, n) {
			t.Fatal(n)
		}
	}
	c, e = config.Load()
	must(e)
	if c.Mode != "native" || c.FailureLimit != 5 {
		t.Fatal("config")
	}
	db, e = database.Open(ctx, dir)
	must(e)
	defer db.Close()
	for _, table := range []string{"accounts", "sessions", "channels", "audit_events", "notifications", "task_runs", "dashboard_layouts"} {
		var count int
		must(db.QueryRow("SELECT count(*) FROM " + table).Scan(&count))
		if count != 0 {
			t.Fatal(table)
		}
	}
	service = auth.New(db, c)
	must(service.Admin(ctx, "owner", "replacement", false))
	if _, e = service.Observe(ctx, token, true); e != auth.Unauthorized {
		t.Fatal("session", e)
	}
	fresh, e := certificate(dir, net.IPv4(127, 0, 0, 1))
	must(e)
	if bytes.Equal(fresh.Certificate[0], old.Certificate[0]) {
		t.Fatal("old certificate")
	}
	for name, data := range keep {
		if !bytes.Equal(data, read(path(name))) {
			t.Fatal(name)
		}
	}
	if !bytes.Equal(ciphertext, read(encrypted)) {
		t.Fatal("scheduled ciphertext changed")
	}
	for _, archive := range []string{path(file), encrypted} {
		restored, e := backup.Unpack(ctx, archive, t.TempDir(), strings.NewReader(id.String()))
		must(e)
		for name := range keep {
			if _, ok := restored.Files[name]; ok {
				t.Fatal(name)
			}
		}
	}
}

func TestResetInterrupted(t *testing.T) {
	t.Run("beforeFirstRemoval", func(t *testing.T) { testResetInterrupted(t, false) })
	t.Run("afterFirstRemoval", func(t *testing.T) { testResetInterrupted(t, true) })
}

func testResetInterrupted(t *testing.T, partial bool) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "qishu.db")
	if err := os.WriteFile(p, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfg, []byte(`{"failureLimit":17}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QISHU_CONFIG", cfg)
	t.Setenv("QISHU_MODE", "mock")
	t.Setenv("QISHU_DATA_DIR", dir)
	t.Setenv("QISHU_LISTEN", "")
	c, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	settings, err := c.PrepareReset()
	if err != nil {
		t.Fatal(err)
	}
	remaining := filepath.Join(dir, "settings-history.json")
	if err = os.WriteFile(remaining, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	files := map[string]resetIdentity{}
	files[remaining], err = resetFile(remaining)
	if err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(dir, "metrics.db")
	if partial {
		if err := os.WriteFile(first, []byte("history"), 0600); err != nil {
			t.Fatal(err)
		}
		files[first], err = resetFile(first)
		if err != nil {
			t.Fatal(err)
		}
	}
	files[p], err = resetFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(p, p+".saved"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(p, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := finishReset(dir, files, settings); err != errResetPending || !exists(dir, "qishu.db") || !settings.Verify() {
		t.Fatal(err)
	}
	for _, lock := range []func(string) (*os.File, error){LockAdmin, lockWeb} {
		if f, e := lock(dir); e != errResetPending {
			if f != nil {
				f.Close()
			}
			t.Fatal(e)
		}
	}

	c, err = config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err = Serve(ctx, c); err != errResetPending {
		t.Fatal(err)
	}
	if err = ScheduledBackup(ctx, c); err != errResetPending {
		t.Fatal(err)
	}
	if _, err = Restore(ctx, c, "", strings.NewReader("")); err != errResetPending {
		t.Fatal(err)
	}
	if err = Reset(ctx, c, func(string, int) bool { t.Fatal("unexpected confirmation"); return false }); err != errResetPending {
		t.Fatal(err)
	}
	if exists(dir, "metrics.db") || !exists(dir, "reset.pending") {
		t.Fatal("unexpected partial state")
	}
	for path, want := range map[string]string{p: "replacement", p + ".saved": "changed", remaining: "untouched"} {
		if got, e := os.ReadFile(path); e != nil || string(got) != want {
			t.Fatal(path, e)
		}
	}
}
