package httpapi

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/disks"
	"qishu/internal/modules/environment"
	"qishu/internal/modules/journal"
	"qishu/internal/modules/monitor"
	"qishu/internal/modules/network"
	"qishu/internal/modules/tasks"
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
)

type revokeWriter struct {
	*httptest.ResponseRecorder
	revoke func()
}

func (w revokeWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(b)
	w.revoke()
	return n, err
}

func TestJournalAccess(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := config.Config{Mode: "native", IdleSeconds: 7200, LifetimeSeconds: 604800, FailureLimit: 1}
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
	const body = `{"text":"searchSecret","export":true}`
	call := func(origin, header, input string, status int, want string, revoke func()) {
		t.Helper()
		r := httptest.NewRequest("POST", host+"/api/journal", strings.NewReader(input))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", header)
		r.AddCookie(&http.Cookie{Name: "__Host-qishu", Value: token})
		rec := httptest.NewRecorder()
		var w http.ResponseWriter = rec
		if revoke != nil {
			w = revokeWriter{rec, revoke}
		}
		h.ServeHTTP(w, r)
		if rec.Code != status || !strings.Contains(rec.Body.String(), want) || rec.Header().Get("Cache-Control") != "no-store" || revoke != nil && rec.Body.Len() != 16384 {
			t.Fatal(rec.Code, rec.Body.Len(), want)
		}
	}
	call("", csrf, body, 403, "forbidden", nil)
	call(host, "", body, 403, "forbidden", nil)
	call(host, csrf, `{"level":"8"}`, 400, "invalid_request", nil)
	call(host, csrf, body, 503, "journal_unavailable", nil)
	s.Journal = func(context.Context, journal.Filter) (journal.Result, error) {
		return journal.Result{}, context.DeadlineExceeded
	}
	call(host, csrf, body, 503, "journal_failed", nil)
	calls := 0
	s.Journal = func(_ context.Context, f journal.Filter) (journal.Result, error) {
		calls++
		if f.Text != "searchSecret" {
			t.Fatal(f)
		}
		return journal.Result{Entries: []journal.Entry{{Message: "password=synthetic" + strings.Repeat("x", 40000)}}}, nil
	}
	call(host, csrf, body, 200, "password=synthetic", nil)
	call(host, csrf, body, 200, "password=synthetic", func() {
		if _, err := db.Exec("UPDATE accounts SET role='reader'"); err != nil {
			t.Fatal(err)
		}
	})
	call(host, csrf, body, 403, "forbidden", nil)
	if err = s.Logout(ctx, token); err != nil {
		t.Fatal(err)
	}
	call(host, csrf, body, 401, "unauthorized", nil)
	var n int
	if err = db.QueryRow("SELECT count(*) FROM audit_events WHERE actor||target||action||result LIKE '%searchSecret%' OR actor||target||action||result LIKE '%synthetic%'").Scan(&n); err != nil || n != 0 || calls != 2 {
		t.Fatal(n, calls, err)
	}
}
