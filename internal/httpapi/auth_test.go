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
)

func TestAuthentication(t *testing.T) {
	db, err := database.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := config.Config{Mode: "native", IdleSeconds: 7200, LifetimeSeconds: 604800, FailureLimit: 1}
	s := auth.New(db, c)
	h := Access(c, New(nil, s))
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
				if out.Data["username"] != "test" || len(out.Data) != 1 {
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
