package environment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInventory(t *testing.T) {
	root := t.TempDir() + "/"
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(root+path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root+path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range probes[:3] {
		write(p.bin, "exit 1")
	}
	write("proc/spl/kstat/zfs/pool/io", "")
	write("etc/samba/smb.conf", "[global]\ninclude = /never/read\n"+strings.Repeat("[test]\npath = /never/read\n", 100000))
	write("etc/exports", "# empty\n")
	write("etc/systemd/system/test.timer", "")
	write("usr/bin/rclone", "exit 0")
	write("etc/systemd/system/test.service", "")
	rows := inspect(t.Context(), root)
	for i, n := range []int{1, 100000, 0, 1} {
		if rows[i].Count == nil || *rows[i].Count != n {
			t.Fatal(rows[i])
		}
	}
	if rows[4].State != "readonly" || rows[3].State != "missing" || rows[0].State != "readonly" {
		t.Fatal(rows)
	}
	write("etc/exports", "unexpected")
	if err := os.Remove(root + "etc/samba/smb.conf"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../exports", root+"etc/samba/smb.conf"); err != nil {
		t.Fatal(err)
	}
	rows = inspect(t.Context(), root)
	if rows[1].Reason != "unreadable" || rows[2].Reason != "incomplete" || rows[1].Count != nil || rows[2].Count != nil {
		t.Fatal(rows)
	}
}

func TestSnapshot(t *testing.T) {
	s := New("mock")
	ctx := t.Context()
	first, err := s.Read(ctx, false, nil)
	if err != nil || first.Helper != nil || first.Stale || len(first.Software) == 0 || first.Software[0].Checks != nil {
		t.Fatal(first, err)
	}
	s.last.ScannedAt = time.Now().Add(-time.Hour).UnixMilli()
	if _, err = s.Read(ctx, true, &Rescan{func() error { return nil }, func(Snapshot) error { return os.ErrPermission }}); err == nil {
		t.Fatal("audit")
	}
	old, err := s.Read(ctx, true, nil)
	if err != nil || !old.Failed || !old.Stale || len(old.Software[0].Checks) == 0 || old.Helper == nil || old.Resources[0].Dependency == "" {
		t.Fatal(old, err)
	}
	fresh, err := s.Read(ctx, true, &Rescan{func() error { return nil }, func(Snapshot) error { return nil }})
	if err != nil || fresh.Failed || fresh.Stale || fresh.ScannedAt <= old.ScannedAt {
		t.Fatal(fresh, err)
	}
}

func TestUnknownToolPaths(t *testing.T) {
	for _, kind := range []string{"missingParent", "linkedParent", "danglingTool", "nonExecutable"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir() + "/"
			if err := os.Mkdir(root+"usr", 0700); err != nil {
				t.Fatal(err)
			}
			dir := root + "usr/sbin"
			var err error
			switch kind {
			case "linkedParent":
				err = os.Symlink(t.TempDir(), dir)
			case "danglingTool", "nonExecutable":
				if err = os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if kind == "danglingTool" {
					err = os.Symlink("missing", dir+"/zpool")
				} else {
					err = os.WriteFile(dir+"/zpool", nil, 0600)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			row := inspect(t.Context(), root)[0]
			if row.Installed != nil || row.State != "unavailable" || row.Reason != "unreadable" {
				t.Fatal(row)
			}
		})
	}
}
