package app

import (
	"archive/tar"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/backup"
	"syscall"
	"testing"

	"filippo.io/age"
)

func TestScheduledBackup(t *testing.T) {
	ctx := t.Context()
	if len(os.Args) == 4 && os.Args[2] == "--" && os.Args[3] == "backup-run" {
		c, e := config.Load()
		if e != nil {
			t.Fatal(e)
		}
		if e = ScheduledBackup(ctx, c); e != nil {
			t.Fatal(e)
		}
		return
	}
	private := func() string {
		d := t.TempDir()
		if err := os.Chmod(d, 0700); err != nil {
			t.Fatal(err)
		}
		return d
	}
	state, dest := private(), private()
	t.Setenv("QISHU_MODE", "mock")
	t.Setenv("QISHU_CONFIG", "")
	t.Setenv("QISHU_DATA_DIR", state)
	t.Setenv("QISHU_BACKUP_DIR", dest)
	t.Setenv("QISHU_BACKUP_KEEP", "1")
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	c, e := config.Load()
	must(e)
	run := func(want bool) {
		t.Helper()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestScheduledBackup$", "--", "backup-run")
		if out, err := cmd.CombinedOutput(); (err == nil) != want {
			t.Fatalf("success=%t err=%v output=%s", want, err, out)
		}
	}
	run(false)
	if _, e = os.Stat(filepath.Join(state, "qishu.db")); !os.IsNotExist(e) {
		t.Fatal("initialized missing database")
	}
	db, e := database.Open(ctx, state)
	must(e)
	must(auth.New(db, c).Admin(ctx, "owner", "synthetic", false))
	id, e := age.GenerateX25519Identity()
	must(e)
	allow := func() error { return nil }
	must(backup.Activate(state, id.Recipient().String(), allow))
	must(backup.Create(ctx, c, db, id.Recipient().String(), nil, allow))
	manual, e := backup.List(state)
	must(e)
	name := manual.Files[0]
	raw, e := os.ReadFile(filepath.Join(state, name))
	must(e)
	must(os.WriteFile(filepath.Join(dest, name), raw, 0600))
	must(db.Close())
	// 此时没有 Web 或 Helper，原库也已关闭。
	run(true)
	latest := func() string {
		list, e := backup.List(dest)
		must(e)
		if len(list.Files) != 2 {
			t.Fatalf("unexpected files %v", list.Files)
		}
		for _, file := range list.Files {
			if file != name {
				return file
			}
		}
		t.Fatal("missing scheduled file")
		return ""
	}
	first := latest()
	lock, e := lockWeb(state)
	must(e)
	run(false)
	must(lock.Close())
	pending := filepath.Join(state, "restore.pending")
	must(os.WriteFile(pending, []byte("pending"), 0600))
	run(false)
	if err := Serve(ctx, c); err != errRestorePending {
		t.Fatal(err)
	}
	must(os.Remove(pending))
	guard, e := backup.Lock(state)
	must(e)
	run(false)
	must(guard.Close())
	other, e := backup.Lock(dest)
	must(e)
	run(false)
	must(other.Close())
	t.Setenv("QISHU_BACKUP_KEEP", "0")
	run(false)
	t.Setenv("QISHU_BACKUP_KEEP", "1")
	if latest() != first {
		t.Fatal("failure pruned previous copy")
	}
	// 用离线私钥读至认证结束，独立打开快照。
	f, e := os.Open(filepath.Join(dest, first))
	must(e)
	reader, e := age.Decrypt(f, id)
	must(e)
	archive := tar.NewReader(reader)
	restored := private()
	for {
		h, e := archive.Next()
		if e == io.EOF {
			break
		}
		must(e)
		if h.Name == "qishu.db" {
			b, e := io.ReadAll(archive)
			must(e)
			must(os.WriteFile(filepath.Join(restored, h.Name), b, 0600))
		}
	}
	_, e = io.Copy(io.Discard, reader)
	must(e)
	must(f.Close())
	copyDB, e := database.OpenExisting(ctx, restored)
	must(e)
	var user string
	must(copyDB.QueryRow("SELECT username FROM accounts").Scan(&user))
	if user != "owner" {
		t.Fatal(user)
	}
	must(copyDB.Close())
	live, e := lockState(state, "web.lock", syscall.LOCK_SH)
	must(e)
	defer live.Close()
	db, e = database.OpenExisting(ctx, state)
	must(e)
	defer db.Close()
	var count int
	must(db.QueryRow("SELECT count(*) FROM notifications WHERE content='backup_schedule_failed' AND audience='admin'").Scan(&count))
	if count != 2 {
		t.Fatal(count)
	}
	run(true)
	if latest() == first {
		t.Fatal("retention did not rotate")
	}
	if _, e = os.Stat(filepath.Join(dest, name)); e != nil {
		t.Fatal("removed manual copy")
	}
	if _, e = os.Stat(filepath.Join(dest, first)); !os.IsNotExist(e) {
		t.Fatal("expired copy still present")
	}
	// 同一目录中旧公钥策略的副本不属于新策略。
	prior := latest()
	next, e := age.GenerateX25519Identity()
	must(e)
	must(os.WriteFile(filepath.Join(state, "backup.pub"), []byte(next.Recipient().String()), 0600))
	run(true)
	run(true)
	files, e := backup.List(dest)
	must(e)
	if len(files.Files) != 3 {
		t.Fatal(files.Files)
	}
	for _, file := range []string{name, prior} {
		if _, e = os.Stat(filepath.Join(dest, file)); e != nil {
			t.Fatal(e)
		}
	}
}
