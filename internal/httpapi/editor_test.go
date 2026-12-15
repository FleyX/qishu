package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/directories"
	"qishu/internal/modules/disks"
	"qishu/internal/modules/environment"
	"qishu/internal/modules/monitor"
	"qishu/internal/modules/network"
	"qishu/internal/modules/tasks"
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
)

func TestEditorHTTP(t *testing.T) {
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
	h := New(nil, s, environment.New("mock"), monitor.New("mock"), tasks.New("mock"), disks.New("mock"), zfs.New("mock"), zfs.NewDatasets("mock", nil), zfs.NewMonitor("mock", nil, nil), network.Reader{})
	for _, text := range []string{"", "private-draft" + strings.Repeat("\n", (64<<10)-13), strings.Repeat("\"", 64<<10)} {
		s.DirectoryOperation = func(_ context.Context, f directories.Frame) directories.Result {
			b, err := json.Marshal(f)
			var decoded directories.Frame
			if err != nil || len(b) > 256<<10 || json.Unmarshal(b, &decoded) != nil || !decoded.Valid() || decoded.Query.Draft == nil || *decoded.Query.Draft != text {
				t.Fatal("invalid helper request")
			}
			r := directories.Result{Code: "conflict", Text: &text, Version: "0L" + id + id, Identity: id, Ticket: grant.Ticket}
			b, err = json.Marshal(r)
			var out directories.Result
			if err != nil || len(b) > 256<<10 || json.Unmarshal(b, &out) != nil {
				t.Fatal("invalid helper response")
			}
			return out
		}
		q := directories.Request{Action: "saveText", Path: root.Path, Revision: root.Revision, Relative: "note", Identity: id, Version: "0L" + id + id, Draft: &text, Confirmed: true, Ticket: grant.Ticket}
		b, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "https://127.0.0.1/api/directories", strings.NewReader(string(b)))
		r.AddCookie(&http.Cookie{Name: "__Host-qishu", Value: token})
		r.Header.Set("Origin", "https://127.0.0.1")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", fmt.Sprintf("%x", sha256.Sum256([]byte("csrf:"+token))))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var reply struct {
			Data directories.Result `json:"data"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Data.Code != "conflict" || reply.Data.Text == nil || *reply.Data.Text != text {
			t.Fatal("HTTP roundtrip", len(text), w.Code, reply.Data.Code)
		}
	}
	events, err := s.Audit(ctx, token, 0)
	data, errJSON := json.Marshal(events)
	if err != nil || errJSON != nil || !strings.Contains(string(data), "directory_saveText") || strings.Contains(string(data), "private-draft") {
		t.Fatal("audit", err, errJSON)
	}
}
