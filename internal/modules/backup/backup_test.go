package backup

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"path/filepath"
	"qishu/internal/config"
	"qishu/internal/database"
	"syscall"
	"testing"
	"time"

	"filippo.io/age"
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

func TestScheduledDiskFull(t *testing.T) {
	ctx := t.Context()
	state, dir := t.TempDir(), t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{state, dir} {
		must(os.Chmod(path, 0700))
	}
	t.Setenv("QISHU_CONFIG", "")
	t.Setenv("QISHU_MODE", "mock")
	t.Setenv("QISHU_DATA_DIR", state)
	c, e := config.Load()
	must(e)
	db, e := database.Open(ctx, state)
	must(e)
	defer db.Close()
	key, e := age.GenerateX25519Identity()
	must(e)
	must(Activate(state, key.Recipient().String(), func() error { return nil }))
	exec := func(query string) { _, err := db.ExecContext(ctx, query); must(err) }
	if Schedule(ctx, c, db, dir, 1) == nil {
		t.Fatal("empty database accepted")
	}
	exec("INSERT INTO accounts(username,password_hash,role) VALUES('owner','synthetic','admin')")
	must(Schedule(ctx, c, db, dir, 1))
	files, e := List(dir)
	must(e)
	old := files.Files[0]
	reject := func() {
		t.Helper()
		if Schedule(ctx, c, db, dir, 1) == nil {
			t.Fatal("invalid snapshot published")
		}
		entries, err := os.ReadDir(dir)
		must(err)
		if len(entries) != 1 || entries[0].Name() != old {
			t.Fatal("previous copy changed", entries)
		}
	}
	pending := filepath.Join(state, "restore.pending")
	must(os.WriteFile(pending, nil, 0600))
	reject()
	must(os.Remove(pending))
	exec("UPDATE accounts SET disabled=1")
	reject()
	exec("UPDATE accounts SET disabled=0")
	exec("PRAGMA foreign_keys=OFF")
	exec("INSERT INTO dashboard_layouts VALUES(999,'{}')")
	exec("PRAGMA foreign_keys=ON")
	reject()
	exec("DELETE FROM dashboard_layouts")
	cert := filepath.Join(state, "https.pem")
	for _, data := range invalidCertificates(t) {
		must(os.WriteFile(cert, data, 0600))
		reject()
		got, err := os.ReadFile(cert)
		must(err)
		if !bytes.Equal(got, data) {
			t.Fatal("certificate modified")
		}
	}
	must(os.Remove(cert))

	e = schedule(ctx, c, dir, 1, func(_ string, verify func() error, target destination) error {
		return target.publish(func(w io.Writer) (string, error) {
			_, err := w.Write([]byte("partial"))
			must(err)
			return "", syscall.ENOSPC
		}, verify)
	})
	if !errors.Is(e, syscall.ENOSPC) {
		t.Fatal(e)
	}
	files, e = List(dir)
	must(e)
	if len(files.Files) != 1 || files.Files[0] != old {
		t.Fatal("retention after failed publication")
	}
	must(files.Check(ctx, dir, old, true))
	defer files.Download.Close()
	r, e := age.Decrypt(files.Download, key)
	must(e)
	_, e = io.Copy(io.Discard, r)
	must(e)
}

func invalidCertificates(t *testing.T) [][]byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var cases [][]byte
	for _, offset := range []time.Duration{-2 * time.Hour, time.Hour, -time.Minute} {
		start := now.Add(offset)
		tmpl := &x509.Certificate{NotBefore: start, NotAfter: start.Add(time.Hour)}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		if offset == -time.Minute {
			// 仅破坏签名，让证书和私钥仍可配对。
			der[len(der)-1] ^= 1
		}
		cases = append(cases, append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: secret})...))
	}
	return cases
}
