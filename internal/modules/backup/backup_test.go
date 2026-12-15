package backup

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestIncompleteBackupNeverPublished(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const name = "backup.pub"
	target := filepath.Join(dir, name)
	if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, failure := range []error{syscall.ENOSPC, errors.New("revoked"), nil} {
		err := publish(dir, func(w io.Writer) (string, error) {
			if _, err := io.WriteString(w, "candidate"); err != nil {
				return "", err
			}
			if failure == syscall.ENOSPC {
				return "", failure
			}
			return name, nil
		}, func() error { return failure })
		if err == nil {
			t.Fatal("published")
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 {
			t.Fatal("temporary artifact")
		}
		b, err := os.ReadFile(target)
		if err != nil || string(b) != "original" {
			t.Fatal("original changed")
		}
	}
	link := filepath.Join(dir, "link")
	if os.Symlink(target, link) != nil {
		t.Fatal("symlink")
	}
	if _, err := read(link, 128); err == nil {
		t.Fatal("symlink accepted")
	}
	if os.Link(target, filepath.Join(dir, "alias")) != nil {
		t.Fatal("link")
	}
	if _, err := read(target, 128); err == nil {
		t.Fatal("alias accepted")
	}
}

func TestPublishDirectoryReplacement(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	err := publish(dir, func(w io.Writer) (string, error) {
		_, e := io.WriteString(w, "candidate")
		return keyName, e
	}, func() error {
		if e := os.Rename(dir, dir+".old"); e != nil {
			t.Fatal(e)
		}
		if e := os.Mkdir(dir, 0700); e != nil {
			t.Fatal(e)
		}
		return os.WriteFile(filepath.Join(dir, ".backup-external"), []byte("keep"), 0600)
	})
	if err == nil {
		t.Fatal("published")
	}
	for _, path := range []string{dir, dir + ".old"} {
		if _, e := os.Stat(filepath.Join(path, keyName)); !os.IsNotExist(e) {
			t.Fatal("unexpected key")
		}
	}
	if b, e := os.ReadFile(filepath.Join(dir, ".backup-external")); e != nil || string(b) != "keep" {
		t.Fatal("replacement removed")
	}
}
