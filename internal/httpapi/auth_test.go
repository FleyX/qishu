package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/environment"
)

func TestAuthentication(t *testing.T) {
	db, err := database.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := config.Config{Mode: "native", IdleSeconds: 7200, LifetimeSeconds: 604800, FailureLimit: 1}
	s := auth.New(db, c)
	h := Access(c, New(nil, s, environment.New("mock")))
	const host = "https://127.0.0.1"
	var cookie *http.Cookie
	var csrf string
	origin := host
	call := func(method, path, body string, status int, want string) {
		t.Helper()
		r := httptest.NewRequest(method, host+"/api/"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", csrf)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out struct {
			Data  map[string]string
			Error struct{ Code string }
		}
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Error.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, out.Error.Code)
		}
		if status == 200 {
			switch {
			case path == "csrf":
				csrf = out.Data["csrf"]
				if csrf == "" {
					t.Fatal("csrf")
				}
			case path == "session" && method != "DELETE":
				if out.Data["username"] != "test" || out.Data["role"] != "admin" || len(out.Data) != 2 {
					t.Fatal("user")
				}
			default:
				if out.Data["status"] != "ok" {
					t.Fatal("status")
				}
			}
		}
		for _, v := range w.Result().Cookies() {
			if !v.Secure || !v.HttpOnly || v.SameSite != http.SameSiteStrictMode || v.Path != "/" || v.Name != "__Host-qishu" {
				t.Fatal("cookie flags")
			}
			cookie = v
		}
	}
	const login = `{"username":"test","password":"synthetic"}`
	const change = `{"password":"synthetic","newPassword":"replacement"}`
	call("GET", "health", "", 200, "")
	call("POST", "admin-init", login, 404, "not_found")
	call("GET", "session", "", 401, "unauthorized")
	call("GET", "csrf", "", 200, "")
	call("POST", "password", change, 401, "unauthorized")
	if err = s.Admin(t.Context(), "test", "synthetic", false); err != nil {
		t.Fatal(err)
	}
	origin = "https://example.invalid"
	call("POST", "session", login, 403, "forbidden")
	origin = host
	call("POST", "session", login, 200, "")
	call("POST", "password", change, 403, "forbidden")
	call("GET", "csrf", "", 200, "")
	origin = ""
	call("DELETE", "session", "", 403, "forbidden")
	origin = host
	call("GET", "session", "", 200, "")
	call("POST", "password", change, 200, "")
	call("GET", "session", "", 401, "unauthorized")
	call("GET", "csrf", "", 200, "")
	call("POST", "session", login, 401, "invalid_credentials")
	call("POST", "session", login, 429, "rate_limited")
}

func TestAccountAuthorizationAndAudit(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := config.Config{Mode: "native", IdleSeconds: 7200, LifetimeSeconds: 604800, FailureLimit: 5}
	s := auth.New(db, c)
	if err = s.Admin(ctx, "owner", "synthetic-secret", false); err != nil {
		t.Fatal(err)
	}
	h := Access(c, New(nil, s, environment.New("mock")))
	const host = "https://127.0.0.1"
	var token, csrf string
	call := func(path, body string, status int, code string) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, host+"/api/"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Origin", host)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", csrf)
		r.AddCookie(&http.Cookie{Name: "__Host-qishu", Value: token})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		out := w.Body.String()
		if !json.Valid(w.Body.Bytes()) || w.Code != status || !strings.Contains(out, code) {
			t.Fatalf("%s: %d expected %d %s", path, w.Code, status, code)
		}
		for _, secret := range []string{token, "synthetic-secret", "reader-secret", "$2a$", csrf} {
			if secret != "" && strings.Contains(out, secret) {
				t.Fatal("credential leaked")
			}
		}
		return out
	}
	login := func(name, password string) {
		t.Helper()
		token, err = s.Login(ctx, name, password, "loopback")
		if err != nil {
			t.Fatal(err)
		}
		csrf = ""
		var out struct{ Data struct{ CSRF string } }
		if err = json.Unmarshal([]byte(call("csrf", "", 200, "csrf")), &out); err != nil {
			t.Fatal(err)
		}
		csrf = out.Data.CSRF
	}
	call("environment", "", 401, "unauthorized")
	call("audit", "", 401, "unauthorized")
	login("owner", "synthetic-secret")
	call("environment", "", 200, `"helper":true`)
	call("environment", "{}", 200, `"mode":"mock"`)
	const create = `{"action":"create","username":"guest","role":"reader","newPassword":"reader-secret"}`
	call("accounts", create, 200, "ok")
	call("accounts", create, 409, "account_conflict")
	call("accounts", `{"action":"disable","id":1,"username":"owner","role":"admin"}`, 400, "confirmation_required")
	call("accounts", `{"action":"disable","id":1,"username":"owner","role":"admin","confirmed":true}`, 409, "last_admin")
	call("accounts", `{"action":"create","username":"other","role":"admin","newPassword":"reader-secret","confirmed":true}`, 400, "confirmation_required")
	call("accounts", `{"action":"create","username":"other","role":"admin","newPassword":"reader-secret","confirmed":true,"confirmUsername":"other","password":"reader-secret"}`, 401, "invalid_credentials")
	call("accounts", "", 200, "guest")
	login("guest", "reader-secret")
	for _, key := range []string{"helper", "dependency", "installed"} {
		if strings.Contains(call("environment", "", 200, "resources"), key) {
			t.Fatal(key)
		}
	}
	call("environment", "{}", 403, "forbidden")
	call("accounts", "", 403, "forbidden")
	call("accounts", create, 403, "forbidden")
	call("audit", "", 403, "forbidden")
	call("session", "", 200, "reader")
	call("password", `{"password":"reader-secret","newPassword":"replacement"}`, 200, "ok")
	call("session", "", 401, "unauthorized")
	login("guest", "replacement")
	if err = s.Logout(ctx, token); err != nil {
		t.Fatal(err)
	}
	login("owner", "synthetic-secret")
	audit := call("audit", "", 200, "createdAt")
	for _, want := range []string{`"actor":"guest","action":"rescan","target":"environment","result":"denied"`, `"actor":"owner","action":"rescan","target":"environment","result":"success"`, `"actor":"guest","action":"audit","target":"-","result":"denied"`, `"actor":"owner","action":"create_reader","target":"guest","result":"failed"`, `"action":"create_reader","target":"guest","result":"success"`} {
		if !strings.Contains(audit, want) {
			t.Fatal(want)
		}
	}
	call("audit?before=1", "", 200, `"data":[]`)
	call("audit?before=-1", "", 400, "invalid_request")
}
