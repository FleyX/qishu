package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json/v2"
	"github.com/go-chi/chi/v5"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"qishu/internal/modules/auth"
)

func credentials(r *http.Request, dst any) bool {
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 4097))
	return err == nil && len(data) <= 4096 && json.Unmarshal(data, dst, json.RejectUnknownMembers(true)) == nil
}

func authError(w http.ResponseWriter, err error) {
	switch err {
	case auth.Denied:
		failure(w, 401, "invalid_credentials")
	case auth.Unauthorized:
		failure(w, 401, "unauthorized")
	case auth.Limited:
		failure(w, 429, "rate_limited")
	case auth.Invalid:
		failure(w, 400, "invalid_request")
	default:
		failure(w, 503, "unavailable")
	}
}

func authRoutes(r chi.Router, s *auth.Service) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if s == nil {
			failure(w, 503, "unavailable")
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" || site == "same-site" {
			failure(w, 403, "forbidden")
			return
		}
		secure := r.URL.Scheme == "https"
		name := "qishu"
		if secure {
			name = "__Host-qishu"
		}
		set := func(value string, age int) {
			http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", Secure: secure, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: age})
		}
		token := ""
		if c, err := r.Cookie(name); err == nil {
			token = c.Value
		}
		ok := func(key, value string) { respond(w, 200, map[string]any{"data": map[string]string{key: value}}) }
		// 登录前也绑定随机 Cookie，登录后轮换，摘要与数据库索引分域。
		if r.URL.Path == "/api/csrf" && token == "" {
			token = rand.Text()
			set(token, 0)
		}
		sum := sha256.Sum256([]byte("csrf:" + token))
		csrf := hex.EncodeToString(sum[:])
		if r.URL.Path == "/api/csrf" {
			ok("csrf", csrf)
			return
		}
		if r.Method != "GET" {
			origin := r.Header.Values("Origin")
			headers := r.Header.Values("X-CSRF-Token")
			if len(origin) != 1 || origin[0] != r.URL.Scheme+"://"+r.Host || token == "" || len(headers) != 1 || subtle.ConstantTimeCompare([]byte(headers[0]), []byte(csrf)) != 1 {
				failure(w, 403, "forbidden")
				return
			}
		}
		ctx := r.Context()
		addr, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil {
			failure(w, 403, "forbidden")
			return
		}
		source := addr.Addr().WithZone("").Unmap().String()
		switch {
		case r.Method == "GET":
			user, err := s.Current(ctx, token)
			if err != nil {
				authError(w, err)
				return
			}
			ok("username", user)
			return
		case r.Method == "DELETE":
			err = s.Logout(ctx, token)
		case r.URL.Path == "/api/password":
			var body struct {
				Password string `json:"password"`
				Next     string `json:"newPassword"`
			}
			if !credentials(r, &body) || body.Password == "" || body.Next == "" {
				authError(w, auth.Invalid)
				return
			}
			err = s.Change(ctx, token, body.Password, body.Next, source)
		default:
			var body struct {
				Username string `json:"username"`
				Password string `json:"password"`
			}
			if !credentials(r, &body) {
				authError(w, auth.Invalid)
				return
			}
			value, err := s.Login(ctx, body.Username, body.Password, source)
			if err != nil {
				authError(w, err)
				return
			}
			set(value, 0)
			ok("username", body.Username)
			return
		}
		if err != nil {
			authError(w, err)
			return
		}
		set("", -1)
		ok("status", "ok")
	}
	r.Get("/api/csrf", handler)
	r.Get("/api/session", handler)
	r.Post("/api/session", handler)
	r.Delete("/api/session", handler)
	r.Post("/api/password", handler)
}
