package auth

import (
	"archive/tar"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"filippo.io/age"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/backup"
	"qishu/internal/modules/monitor"
	"strings"
	"testing"
)

func TestEncryptedBackup(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QISHU_DATA_DIR", dir)
	t.Setenv("QISHU_MODE", "mock")
	t.Setenv("QISHU_LISTEN", "")
	path := filepath.Join(dir, "panel.json")
	raw := []byte(`{"historyLimit":17}`)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QISHU_CONFIG", path)
	c, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, c)
	live := monitor.New("mock")
	defer live.StartHistory(dir)()
	s.BackupMetrics = live.Snapshot
	if err = s.Admin(ctx, "owner", "synthetic", false); err != nil {
		t.Fatal(err)
	}
	token, err := s.Login(ctx, "owner", "synthetic", "local")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `INSERT INTO dashboard_layouts SELECT id,'preferences' FROM accounts;
 INSERT INTO notifications(created_at,content,audience) VALUES(1,'notice','admin');
 INSERT INTO channels(kind,config) VALUES('smtp','synthetic-secret'); INSERT INTO task_runs(timer,service,invocation,started,ended,result) VALUES('timer','job','test',1,2,'summary')`); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(nil)
	pair := server.TLS.Certificates[0]
	server.Close()
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	cert := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pair.Certificate[0]}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})...)
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("https.pem", cert)
	versions := []byte(`[{"id":"ABCDEFGHIJ","createdAt":1,"policy":{"idleSeconds":60,"lifetimeSeconds":600,"failureLimit":5,"historyLimit":17}}]`)
	write("settings-history.json", versions)
	excluded := []string{"passwd", "samba", "reserved-ids", "system.timer", "script", "shares.conf", "user-data", "zfs-key", "protection-credentials", "previous.age"}
	for _, name := range excluded {
		write(name, []byte("excluded"))
	}
	id, _ := age.GenerateX25519Identity()
	wrong, _ := age.GenerateX25519Identity()
	recipient := id.Recipient().String()
	var out backup.Result
	call := func(in BackupRequest) error {
		out = backup.Result{}
		return s.Backup(ctx, token, "local", in, func(v backup.Result) error {
			out = v
			if v.Download != nil {
				out.Ciphertext, err = io.ReadAll(v.Download)
				return err
			}
			return nil
		})
	}
	must := func(in BackupRequest) {
		t.Helper()
		if err := call(in); err != nil {
			t.Fatal(in.Action, err)
		}
	}
	decrypt := func(data []byte, id *age.X25519Identity) ([]byte, error) {
		reader, err := age.Decrypt(bytes.NewReader(data), id)
		if err != nil {
			return nil, err
		}
		return io.ReadAll(reader)
	}
	challenge := BackupRequest{Action: "challenge", Recipient: recipient}
	activate := BackupRequest{Action: "activate", Recipient: recipient, Password: "synthetic"}
	must(challenge)
	if call(activate) == nil {
		t.Fatal("missing proof accepted")
	}
	must(challenge)
	sample := out.Ciphertext
	proof, err := decrypt(sample, id)
	if err != nil {
		t.Fatal(err)
	}
	sample[len(sample)-1] ^= 1
	if _, err = decrypt(sample, id); err == nil {
		t.Fatal("damaged sample")
	}
	activate.Proof = string(proof)
	must(activate)
	if call(activate) == nil {
		t.Fatal("replay")
	}
	create := BackupRequest{Action: "create", Recipient: recipient}
	must(create)
	write("settings.pending", []byte("pending"))
	if call(create) == nil {
		t.Fatal("pending settings accepted")
	}
	var notices int
	if err = db.QueryRow("SELECT count(*) FROM notifications WHERE content='backup_create_failed' AND audience='admin'").Scan(&notices); err != nil || notices != 1 {
		t.Fatal(notices, err)
	}
	if err = os.Remove(filepath.Join(dir, "settings.pending")); err != nil {
		t.Fatal(err)
	}
	if call(BackupRequest{Action: "download", File: "../https.pem"}) == nil {
		t.Fatal("invalid filename")
	}
	create.History = true
	must(create)
	if len(out.Files) != 2 {
		t.Fatal(out.Files)
	}
	for _, file := range out.Files {
		download := BackupRequest{Action: "download", File: file}
		must(download)
		data := out.Ciphertext
		if bytes.Contains(data, []byte("synthetic-secret")) {
			t.Fatal("plaintext")
		}
		if _, err = decrypt(data, wrong); err == nil {
			t.Fatal("wrong identity")
		}
		plain, err := decrypt(data, id)
		if err != nil {
			t.Fatal(err)
		}
		tr := tar.NewReader(bytes.NewReader(plain))
		parts := map[string][]byte{}
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			parts[h.Name], err = io.ReadAll(tr)
			if err != nil {
				t.Fatal(err)
			}
		}
		history := strings.Contains(file, "-history-")
		expected := 5
		if history {
			expected++
		}
		if !bytes.Equal(parts["settings-history.json"], versions) || !bytes.Equal(parts["config.json"], raw) || len(parts) != expected || history != (len(parts["metrics.db"]) > 0) || len(parts["manifest.json"]) == 0 {
			t.Fatal("scope")
		}
		if _, err = tls.X509KeyPair(parts["https.pem"], parts["https.pem"]); err != nil {
			t.Fatal(err)
		}
		restore := t.TempDir()
		if err = os.WriteFile(filepath.Join(restore, "qishu.db"), parts["qishu.db"], 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = database.Check(ctx, restore); err != nil {
			t.Fatal(err)
		}
		restored, err := database.Open(ctx, restore)
		if err != nil {
			t.Fatal(err)
		}
		var count int
		if err = restored.QueryRowContext(ctx, `SELECT count(*) FROM accounts JOIN dashboard_layouts ON accounts.id=account_id,notifications
 WHERE username='owner' AND layout='preferences' AND content='notice' AND EXISTS(SELECT 1 FROM audit_events WHERE action='backup_create')`).Scan(&count); err != nil || count != 1 {
			t.Fatal("account state missing", err)
		}
		var secret, result string
		err = restored.QueryRowContext(ctx, "SELECT config,result FROM channels,task_runs").Scan(&secret, &result)
		restored.Close()
		if err != nil || secret != "synthetic-secret" || result != "summary" {
			t.Fatal("state missing", err)
		}
		data[len(data)-1] ^= 1
		if _, err = decrypt(data, id); err == nil {
			t.Fatal("corrupted archive")
		}
		write(file, data)
		must(download)
		if out.Checked == nil || *out.Checked || len(out.Ciphertext) != 0 {
			t.Fatal("corruption ignored")
		}
	}
	for _, name := range excluded {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(b) != "excluded" {
			t.Fatal(name)
		}
	}
	if _, err = db.ExecContext(ctx, "UPDATE accounts SET role='reader'"); err != nil {
		t.Fatal(err)
	}
	if call(BackupRequest{Action: "download"}) != Forbidden {
		t.Fatal("reader")
	}
}
