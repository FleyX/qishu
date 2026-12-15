package httpapi

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/disks"
	"qishu/internal/modules/environment"
	"time"

	"qishu/internal/modules/monitor"
	"qishu/internal/modules/network"
	"qishu/internal/modules/tasks"
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
)

type backupWriter struct {
	*httptest.ResponseRecorder
	deadline time.Time
	after    func()
}

func (w *backupWriter) SetWriteDeadline(d time.Time) error { w.deadline = d; return nil }
func (w *backupWriter) Write(p []byte) (int, error) {
	if w.deadline.Before(time.Now()) || time.Until(w.deadline) > 10*time.Second {
		return 0, os.ErrDeadlineExceeded
	}
	n, e := w.ResponseRecorder.Write(p)
	if w.after != nil {
		w.after()
	}
	return n, e
}

func TestBackupAccess(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := config.Config{DataDir: dir, Mode: "native", IdleSeconds: 7200, LifetimeSeconds: 604800, FailureLimit: 1}
	s := auth.New(db, c)
	if err = s.Admin(ctx, "owner", "synthetic", false); err != nil {
		t.Fatal(err)
	}
	token, err := s.Login(ctx, "owner", "synthetic", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	h := Access(c, New(nil, s, environment.New("mock"), monitor.New("mock"), tasks.New("mock"), disks.New("mock"), zfs.New("mock"), zfs.NewDatasets("mock", nil), zfs.NewMonitor("mock", nil, nil), network.Reader{}))
	const host = "https://127.0.0.1"
	csrf := fmt.Sprintf("%x", sha256.Sum256([]byte("csrf:"+token)))
	data := "age-encryption.org/v1\n" + strings.Repeat("x", 300000)
	name := fmt.Sprintf("panel-1800000000000-core-%x.age", sha256.Sum256([]byte(data)))
	path := filepath.Join(dir, name)
	if err = os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	call := func(origin, header string, status int, after func()) *backupWriter {
		t.Helper()
		r := httptest.NewRequest("POST", host+"/api/backups", strings.NewReader(fmt.Sprintf(`{"action":"download","file":%q}`, name)))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", header)
		r.AddCookie(&http.Cookie{Name: "__Host-qishu", Value: token})
		w := &backupWriter{ResponseRecorder: httptest.NewRecorder(), after: after}
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatal(w.Code)
		}
		return w
	}
	call("", csrf, 403, nil)
	call(host, "", 403, nil)
	w := call(host, csrf, 200, nil)
	if w.Body.String() != data || w.Header().Get("Content-Type") != "application/octet-stream" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("download")
	}
	w = call(host, csrf, 200, func() {
		if _, e := db.Exec("UPDATE accounts SET role='reader'"); e != nil {
			t.Fatal(e)
		}
	})
	if w.Body.Len() != 256<<10 {
		t.Fatal("revoked", w.Body.Len())
	}
	call(host, csrf, 403, nil)
	if err = s.Logout(ctx, token); err != nil {
		t.Fatal(err)
	}
	call(host, csrf, 401, nil)
}
