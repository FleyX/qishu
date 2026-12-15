package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"net/url"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/directories"
	"strings"
	"testing"
	"time"
)

func TestTransferRequest(t *testing.T) {
	ctx := t.Context()
	db, e := database.Open(ctx, t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s := auth.New(db, config.Config{Mode: "native", DataDir: "/data/panel", IdleSeconds: 7200, LifetimeSeconds: 604800, FailureLimit: 1})
	if e = s.Admin(ctx, "owner", "synthetic", false); e != nil {
		t.Fatal(e)
	}
	token, e := s.Login(ctx, "owner", "synthetic", "loopback")
	if e != nil {
		t.Fatal(e)
	}
	id := strings.Repeat("a", 64)
	s.DirectoryOperation = func(context.Context, directories.Frame) directories.Result {
		return directories.Result{Code: "ok", Proof: id, Next: &directories.Permissions{UID: 123, GID: 456}}
	}
	do := func(q directories.Request) directories.Result {
		r, e := s.Directories(ctx, token, "loopback", "", "", q)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	grant := directories.Request{Action: "grant", Path: "/data/docs", User: "owner", Group: "team", Mode: "0750", FileMode: "0640", Confirmed: true, Ticket: strings.Repeat("x", 26)}
	do(grant)
	root := do(directories.Request{Action: "roots"}).Roots[0]
	q := directories.Request{Action: "download", Path: root.Path, Revision: root.Revision, Relative: "file", Identity: id, Size: 3}
	call := func(body string, code int, want string) {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/transfer", strings.NewReader(body))
		b, _ := json.Marshal(q)
		r.Header.Set("X-Qishu-Transfer", url.PathEscape(string(b)))
		r.Header.Set("Content-Type", "application/octet-stream")
		w := httptest.NewRecorder()
		transferRequest(w, r, s, token)
		if w.Code != code || !strings.Contains(w.Body.String(), want) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	s.FileTransfer = func(ctx context.Context, f directories.Frame, src io.Reader, dst io.Writer, check directories.BeginPublish) directories.Result {
		release := check()
		if release == nil || f.Query.Proof != id {
			t.Fatal("authorization")
		}
		release()
		if f.Query.Action == "download" {
			io.WriteString(dst, "abc")
		} else if b, e := io.ReadAll(src); e != nil || string(b) != "abc" || f.Query.DefaultIDs != "123:456" {
			t.Fatal("upload")
		}
		return directories.Result{Code: "ok"}
	}
	call("", 200, "abc")
	call("x", 400, "invalid_request")
	q.Action = "upload"
	q.Destination = q.Relative
	q.Relative = ""
	q.Conflict = "skip"
	q.Confirmed = true
	q.Ticket = grant.Ticket
	call("ab", 400, "invalid_request")
	call("abcd", 400, "invalid_request")
	call("abc", 200, "ok")
	s.FileTransfer = func(ctx context.Context, f directories.Frame, src io.Reader, dst io.Writer, check directories.BeginPublish) directories.Result {
		do(directories.Request{Action: "revoke", Path: root.Path, Revision: root.Revision, Confirmed: true})
		if check() != nil {
			t.Fatal("revoked")
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("still active")
		}
		return directories.Result{Code: "unknown"}
	}
	call("abc", 403, "forbidden")
	call("abc", 403, "forbidden")
}
