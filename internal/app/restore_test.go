package app

import (
	"bytes"
	"crypto/sha256"
	"filippo.io/age"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/backup"
	"qishu/internal/modules/monitor"
	"strings"
	"syscall"
	"testing"
)

func exists(dir, name string) bool {
	_, err := os.Lstat(filepath.Join(dir, name))
	return !os.IsNotExist(err)
}
func TestRestore(t *testing.T) {
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	dir := t.TempDir()
	must(os.Chmod(dir, 0700))
	path := func(name string) string { return filepath.Join(dir, name) }
	read := func(p string) []byte { t.Helper(); b, e := os.ReadFile(p); must(e); return b }
	write := func(p, v string) { t.Helper(); must(os.WriteFile(p, []byte(v), 0600)) }
	cfg := filepath.Join(t.TempDir(), "panel.json")
	write(cfg, `{"failureLimit":12}`)
	t.Setenv("QISHU_CONFIG", cfg)
	t.Setenv("QISHU_DATA_DIR", dir)
	t.Setenv("QISHU_MODE", "native")
	t.Setenv("QISHU_LISTEN", "")
	t.Setenv("QISHU_TASK_DAYS", "")
	t.Setenv("QISHU_NOTIFICATION_DAYS", "")
	settings := `[{"id":"ABCDEFGHIJ","createdAt":1,"policy":{"idleSeconds":10,"lifetimeSeconds":100,"failureLimit":4,"historyLimit":10}}]`
	write(path("settings-history.json"), settings)
	c, e := config.Load()
	must(e)
	db, e := database.Open(ctx, dir)
	must(e)
	s := auth.New(db, c)
	must(s.Admin(ctx, "owner", "synthetic", false))
	token, e := s.Login(ctx, "owner", "synthetic", "local")
	must(e)
	_, e = db.ExecContext(ctx, `INSERT INTO dashboard_layouts SELECT id,'prefs' FROM accounts;
 INSERT INTO file_roots VALUES('/data','rev','proof','{}');
 INSERT INTO operations VALUES('1','permissions','running',30,'{}',1);
 INSERT INTO channels(kind,enabled,config) VALUES('smtp',1,'secret');
 INSERT INTO deliveries VALUES(1,1,'smtp','suppressed','');
 INSERT INTO alert_details VALUES(1,'notice','pending','');`)
	must(e)
	_, e = certificate(dir, net.IPv4(127, 0, 0, 1))
	must(e)
	cert := read(path("https.pem"))
	id, e := age.GenerateX25519Identity()
	must(e)
	authz := func() error { return nil }
	recipient := id.Recipient().String()
	must(backup.Activate(dir, recipient, authz))
	excluded := []string{"passwd", "samba", "reserved-ids", "system.timer", "script", "shares.conf", "user-data", "zfs-key", "protection-credentials", "previous.age"}
	for _, name := range excluded {
		write(path(name), "original")
	}
	must(backup.Create(ctx, c, db, recipient, nil, authz))
	initHistory := monitor.New("mock")
	initHistory.StartHistory(dir)()
	history, _, e := database.OpenMetrics(dir)
	must(e)
	_, e = history.Exec("INSERT INTO samples VALUES('native',1,5,1,x'7b7d')")
	must(e)
	must(history.Close())
	live := monitor.New("mock")
	stop := live.StartHistory(dir)
	metrics, e := live.Snapshot(ctx, dir)
	must(e)
	must(backup.Create(ctx, c, db, recipient, metrics, authz))
	metrics.Close()
	stop()
	files, e := backup.List(dir)
	must(e)
	if len(files.Files) != 2 {
		t.Fatal(files)
	}
	// 关闭写入连接后从独立入口生成副本，先用它恢复，避免手动副本掩盖遗漏。
	must(db.Close())
	dest := t.TempDir()
	must(os.Chmod(dest, 0700))
	t.Setenv("QISHU_BACKUP_DIR", dest)
	t.Setenv("QISHU_BACKUP_KEEP", "1")
	stale := c
	stale.FailureLimit++
	if err := ScheduledBackup(ctx, stale); err != config.Conflict {
		t.Fatal("stale configuration", err)
	}
	must(ScheduledBackup(ctx, c))
	scheduled, e := backup.List(dest)
	must(e)
	if len(scheduled.Files) != 1 {
		t.Fatal(scheduled)
	}
	copyPath := filepath.Join(dest, scheduled.Files[0])
	db, e = database.OpenExisting(ctx, dir)
	must(e)
	_, e = db.ExecContext(ctx, "DELETE FROM sessions; UPDATE accounts SET username='later'; DELETE FROM channels; DELETE FROM dashboard_layouts")
	must(e)
	must(db.Close())
	for _, name := range excluded {
		write(path(name), "later")
	}
	write(cfg, `{"failureLimit":15}`)
	write(path("https.pem"), "old")
	c, e = config.Load()
	must(e)
	original := read(path("qishu.db"))
	reject := func(file, key string) {
		t.Helper()
		if _, e := Restore(ctx, c, file, strings.NewReader(key)); e == nil || !bytes.Equal(read(path("qishu.db")), original) || string(read(path("https.pem"))) != "old" || exists(dir, "restore.pending") {
			t.Fatal("unsafe failure", e)
		}
	}
	file := path(files.Files[0])
	must(os.Remove(path("settings-history.json")))
	for _, name := range []string{"QISHU_TASK_DAYS", "QISHU_NOTIFICATION_DAYS"} {
		t.Setenv(name, "7")
		c, e = config.Load()
		must(e)
		if _, err := Restore(ctx, c, file, strings.NewReader(id.String())); err == nil || !strings.Contains(err.Error(), name+" 90/7") || !bytes.Equal(original, read(path("qishu.db"))) || exists(dir, "restore.pending") {
			t.Fatal(name, err)
		}
		t.Setenv(name, "90")
	}
	c, e = config.Load()
	must(e)
	wrong, e := age.GenerateX25519Identity()
	must(e)
	reject(file, wrong.String())
	shared, e := lockState(dir, "web.lock", syscall.LOCK_SH)
	must(e)
	if _, err := Restore(ctx, c, copyPath, strings.NewReader(id.String())); err != errWebLock {
		t.Fatal(err)
	}
	must(shared.Close())
	lock, e := lockWeb(dir)
	must(e)
	if err := ScheduledBackup(ctx, c); err != errWebLock {
		t.Fatal(err)
	}
	reject(file, id.String())
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRestoreLockChild$")
	child.Env = append(os.Environ(), "QISHU_TEST_RESTORE_LOCK="+dir)
	if b, e := child.CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	lock.Close()
	lock, e = LockAdmin(dir)
	must(e)
	reject(file, id.String())
	lock.Close()
	damaged := read(file)
	damaged[len(damaged)-1] ^= 1
	bad := file[:len(file)-68] + fmt.Sprintf("%x.age", sha256.Sum256(damaged))
	must(os.WriteFile(bad, damaged, 0600))
	reject(bad, id.String())
	must(os.Mkdir(path("restore.pending"), 0700))
	if Serve(ctx, c) != errRestorePending {
		t.Fatal("startup not blocked")
	}
	if err := ScheduledBackup(ctx, c); err != errRestorePending {
		t.Fatal(err)
	}
	if _, err := Restore(ctx, c, copyPath, strings.NewReader(id.String())); err != errRestorePending {
		t.Fatal(err)
	}
	must(os.Remove(path("restore.pending")))
	for i, name := range []string{copyPath, path(files.Files[0]), path(files.Files[1])} {
		old, e := Restore(ctx, c, name, strings.NewReader(id.String()+"\n"))
		must(e)
		if i == 0 && (!bytes.Equal(read(filepath.Join(old, "qishu.db")), original) || string(read(filepath.Join(old, "config.json"))) != `{"failureLimit":15}` || string(read(filepath.Join(old, "https.pem"))) != "old") {
			t.Fatal("missing originals")
		}
		c, e = config.Load()
		must(e)
		if string(read(path("settings-history.json"))) != settings || c.FailureLimit != 12 || !bytes.Equal(cert, read(path("https.pem"))) || exists(dir, "metrics.db") != strings.Contains(filepath.Base(name), "-history-") {
			t.Fatal("scope")
		}
		if strings.Contains(filepath.Base(name), "-history-") {
			history, _, e := database.OpenMetrics(dir)
			must(e)
			var point string
			must(history.QueryRow("SELECT point FROM samples WHERE at=1").Scan(&point))
			if point != "{}" {
				t.Fatal("metrics")
			}
			must(history.Close())
		}
		db, e = database.Open(ctx, dir)
		must(e)
		var ok int
		must(db.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM sessions) AND NOT EXISTS(SELECT 1 FROM file_roots)
 AND EXISTS(SELECT 1 FROM channels WHERE enabled=0 AND config='secret')
 AND EXISTS(SELECT 1 FROM accounts JOIN dashboard_layouts ON accounts.id=account_id WHERE username='owner' AND layout='prefs')
 AND EXISTS(SELECT 1 FROM operations WHERE status='unknown')
 AND EXISTS(SELECT 1 FROM alert_details WHERE phase='unknown')`).Scan(&ok))
		if ok != 1 {
			t.Fatal("isolation")
		}
		if _, e = auth.New(db, c).Observe(ctx, token, true); e != auth.Unauthorized {
			t.Fatal("old session", e)
		}
		_, e = auth.New(db, c).Login(ctx, "owner", "synthetic", "local")
		must(e)
		must(db.Close())
		for _, n := range excluded {
			if string(read(path(n))) != "later" {
				t.Fatal(n)
			}
		}
	}
}

func TestRestoreInterrupted(t *testing.T) {
	for _, fault := range []string{"missing", "replacement", "rewrite", "extra", "space", "partial", "final"} {
		t.Run(fault, func(t *testing.T) {
			must := func(e error) {
				t.Helper()
				if e != nil {
					t.Fatal(e)
				}
			}
			dir := t.TempDir()
			pending := filepath.Join(dir, "restore.pending")
			old, stage := filepath.Join(pending, "old"), filepath.Join(pending, "new")
			must(os.MkdirAll(old, 0700))
			must(os.Mkdir(stage, 0700))
			names := []string{"qishu.db", "metrics.db"}
			originals := map[string]os.FileInfo{}
			files := map[string]backup.Candidate{}
			for _, name := range names {
				dst, src := filepath.Join(dir, name), filepath.Join(stage, name)
				must(os.WriteFile(dst, []byte("old"), 0600))
				st, e := preserve(dst, filepath.Join(old, name))
				must(e)
				originals[name] = st
				must(os.WriteFile(src, []byte("new"), 0600))
				f, e := fingerprint(src)
				must(e)
				files[name] = f
			}
			db := filepath.Join(stage, names[0])
			switch fault {
			case "missing":
				must(os.Remove(db))
			case "replacement":
				must(os.WriteFile(db+".other", []byte("new"), 0600))
				must(os.Rename(db+".other", db))
			case "rewrite":
				must(os.WriteFile(db, []byte("bad"), 0600))
				stamp := files[names[0]].Info.ModTime()
				must(os.Chtimes(db, stamp, stamp))
			case "extra":
				must(os.WriteFile(filepath.Join(stage, "https.pem"), []byte("extra"), 0600))
			}
			applied := false
			_, err := switchRestore(dir, pending, pending+"-complete", names, originals, files, func() error {
				applied = true
				switch fault {
				case "space":
					return syscall.ENOSPC
				case "partial":
					return os.Remove(filepath.Join(stage, names[1]))
				case "final":
					return os.WriteFile(filepath.Join(stage, "unknown"), []byte("extra"), 0600)
				}
				return nil
			}, func() bool { return true })
			if err != errRestorePending || applied != (fault == "space" || fault == "partial" || fault == "final") {
				t.Fatal(err, applied)
			}
			if lock, e := lockWeb(dir); e != errRestorePending {
				if lock != nil {
					lock.Close()
				}
				t.Fatal("pending ignored")
			}
			for i, name := range names {
				b, e := os.ReadFile(filepath.Join(old, name))
				must(e)
				if string(b) != "old" {
					t.Fatal("lost original", name)
				}
				want := "old"
				if fault == "partial" && i == 0 || fault == "final" {
					want = "new"
				}
				b, e = os.ReadFile(filepath.Join(dir, name))
				must(e)
				if string(b) != want {
					t.Fatal(name, string(b))
				}
			}
		})
	}
}

func TestRestoreLockChild(t *testing.T) {
	if dir := os.Getenv("QISHU_TEST_RESTORE_LOCK"); dir != "" {
		if lock, e := lockWeb(dir); e != errWebLock {
			if lock != nil {
				lock.Close()
			}
			t.Fatal("cross-process lock")
		}
	}
}
