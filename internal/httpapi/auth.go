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
	"net/url"
	"qishu/internal/config"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/directories"
	"qishu/internal/modules/disks"
	"qishu/internal/modules/environment"
	"qishu/internal/modules/identities"
	"qishu/internal/modules/monitor"
	"qishu/internal/modules/network"
	"qishu/internal/modules/packages"
	"qishu/internal/modules/power"
	"qishu/internal/modules/processes"
	"qishu/internal/modules/remotes"
	"qishu/internal/modules/services"
	"qishu/internal/modules/shares"
	"qishu/internal/modules/tasks"
	"qishu/internal/modules/zfs"
	"strconv"
)

func credentials(r *http.Request, dst any) bool {
	return decodeBody(r, dst, 4096)
}
func decodeBody(r *http.Request, dst any, limit int64) bool {
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	return err == nil && int64(len(data)) <= limit && json.Unmarshal(data, dst, json.RejectUnknownMembers(true)) == nil
}

func authError(w http.ResponseWriter, err error) {
	switch err {
	case config.ReadOnly:
		failure(w, 409, "settings_readonly")
	case config.Conflict:
		failure(w, 409, "settings_conflict")
	case config.Recovery:
		failure(w, 503, "settings_recovery")
	case auth.CannotCancel:
		failure(w, 409, "cannot_cancel")
	case auth.ScanBusy:
		failure(w, 409, "scan_busy")
	case auth.Forbidden:
		failure(w, 403, "forbidden")
	case auth.LastAdmin:
		failure(w, 409, "last_admin")
	case auth.Conflict:
		failure(w, 409, "account_conflict")
	case auth.Missing:
		failure(w, 404, "not_found")
	case auth.Confirmation:
		failure(w, 400, "confirmation_required")
	case auth.Denied:
		failure(w, 401, "invalid_credentials")
	case auth.Unauthorized:
		failure(w, 401, "unauthorized")
	case auth.Limited:
		failure(w, 429, "rate_limited")
	case auth.Invalid, config.InvalidPolicy:
		failure(w, 400, "invalid_request")
	default:
		failure(w, 503, "unavailable")
	}
}

func authRoutes(r chi.Router, s *auth.Service, scanner *environment.Scanner, live *monitor.Sampler, inventory tasks.Reader, disksRead disks.Reader, poolsRead zfs.Reader, datasetsRead zfs.DatasetReader, monitorRead zfs.MonitorReader, netRead network.Reader) {
	snapshotsRead := zfs.NewSnapshots(poolsRead)
	if s != nil && s.ObservationOnly {
		r.Use(observation)
	}
	sessionData := func(user auth.Identity) any {
		if s != nil && s.ObservationOnly {
			return struct {
				auth.Identity
				Observation bool `json:"observation"`
			}{user, true}
		}
		return user
	}
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if s == nil {
			failure(w, 503, "unavailable")
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" || site == "same-site" {
			s.Reject(r.Context(), "", auth.Forbidden)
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
				s.Reject(r.Context(), token, auth.Forbidden)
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
		case r.URL.Path == "/api/backups":
			backupRequest(w, r, s, token, source)
			return
		case r.URL.Path == "/api/journal":
			journalQuery(w, r, s, token)
			return
		case r.URL.Path == "/api/zfs/snapshots":
			if r.URL.RawQuery != "" {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.Snapshots(ctx, token, snapshotsRead)
			if err != nil {
				authError(w, err)
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/disks/check":
			var q disks.Check
			if r.URL.RawQuery != "" || !credentials(r, &q) {
				authError(w, auth.Invalid)
				return
			}
			result, err := s.DiskCheck(ctx, token, q)
			if err != nil {
				authError(w, err)
				return
			}
			if live != nil && result.Reading != nil {
				live.Remember(q.Name, result.Sequence, *result.Reading)
			}
			reply := map[string]any{"code": result.Code, "ticket": result.Ticket}
			if result.Power != nil {
				reply["power"] = result.Power
			}
			if result.Reading != nil {
				reply["reading"] = result.Reading
			}
			respond(w, 200, map[string]any{"data": reply})
			return
		case r.URL.Path == "/api/protection" && r.Method == "POST":
			var change auth.GoalChange
			if r.URL.RawQuery != "" || !credentials(r, &change) {
				authError(w, auth.Invalid)
				return
			}
			if err = s.ChangeGoal(ctx, token, change, poolsRead); err != nil {
				if err == tasks.ErrTarget {
					failure(w, 503, "unavailable")
					return
				}
				authError(w, err)
				return
			}
			ok("status", "ok")
			return
		case r.URL.Path == "/api/alerts" && r.Method == "POST":
			var p auth.AlertPolicy
			if !decodeBody(r, &p, 160<<10) {
				authError(w, auth.Invalid)
				return
			}
			if err = s.ChangeAlerts(ctx, token, p); err != nil {
				authError(w, err)
				return
			}
			ok("status", "ok")
			return
		case r.URL.Path == "/api/monitor" && r.Method == "POST":
			var m auth.SamplingChange
			if !credentials(r, &m) {
				authError(w, auth.Invalid)
				return
			}
			if live == nil {
				failure(w, 503, "unavailable")
				return
			}
			if err = s.ChangeSampling(ctx, token, live, m); err != nil {
				authError(w, err)
				return
			}
			ok("status", "ok")
			return
		case r.URL.Path == "/api/notifications" && r.Method == "POST":
			var m struct {
				ID int64 `json:"id"`
			}
			if !credentials(r, &m) {
				authError(w, auth.Invalid)
				return
			}
			if err = s.MarkRead(ctx, token, m.ID); err != nil {
				authError(w, err)
				return
			}
			ok("status", "ok")
			return
		case r.URL.Path == "/api/zfs/transfer":
			var q auth.TransferRequest
			if r.URL.RawQuery != "" || !credentials(r, &q) {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.TransferPool(ctx, token, source, q)
			if err != nil {
				authError(w, err)
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/zfs/encryption":
			var q auth.KeyChangeRequest
			if r.URL.RawQuery != "" || !decodeBody(r, &q, 16384) {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.ManageKeys(ctx, token, source, q)
			if err != nil {
				authError(w, err)
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/zfs/create":
			var q auth.PoolCreationRequest
			if r.URL.RawQuery != "" || !decodeBody(r, &q, 16384) {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.CreatePool(ctx, token, source, q)
			if err != nil {
				authError(w, err)
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/disks/initialize":
			var q auth.InitializationRequest
			if r.URL.RawQuery != "" || !credentials(r, &q) {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.Initialize(ctx, token, source, q)
			if err != nil {
				authError(w, err)
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/zfs/replace":
			var q auth.ReplacementRequest
			if r.URL.RawQuery != "" || !credentials(r, &q) {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.Replace(ctx, token, source, q)
			if err != nil {
				authError(w, err)
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/zfs/properties":
			var q zfs.Change
			if r.URL.RawQuery != "" || !credentials(r, &q) {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.Properties(ctx, token, q)
			if err != nil {
				authError(w, err)
				return
			}
			switch out.Code {
			case "preview", "ok", "partial", "unknown", "failed":
				respond(w, 200, map[string]any{"data": out})
			case "unavailable":
				failure(w, 503, "dataset_unavailable")
			default:
				failure(w, 409, "dataset_"+out.Code)
			}
			return
		case r.URL.Path == "/api/power":
			var q struct {
				power.Request
				Password string `json:"password"`
				Confirm  string `json:"confirmTarget"`
			}
			if r.URL.RawQuery != "" || r.URL.ForceQuery || !decodeBody(r, &q, 4096) {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.Power(ctx, token, source, q.Password, q.Confirm, q.Request)
			if err != nil {
				authError(w, err)
				return
			}
			if out.Code == "unavailable" {
				failure(w, 503, "unavailable")
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/transfer":
			transferRequest(w, r, s, token)
			return
		case r.URL.Path == "/api/directories":
			var q struct {
				directories.Request
				Confirm  string `json:"confirm"`
				Password string `json:"password"`
			}
			if r.URL.RawQuery != "" || r.URL.ForceQuery || !decodeBody(r, &q, 160<<10) {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.Directories(ctx, token, source, q.Password, q.Confirm, q.Request)
			if err != nil {
				authError(w, err)
				return
			}
			if out.Code == "unavailable" {
				failure(w, 503, "unavailable")
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/processes":
			var q struct {
				processes.Request
				Password string `json:"password"`
				Confirm  string `json:"confirmTarget"`
			}
			if r.URL.RawQuery != "" || r.URL.ForceQuery || !decodeBody(r, &q, 8192) {
				authError(w, auth.Invalid)
				return
			}
			if s.ObservationOnly && q.Action != "summary" && q.Action != "list" {
				authError(w, auth.Forbidden)
				return
			}
			out, err := s.Processes(ctx, token, source, q.Password, q.Confirm, q.Request)
			if err != nil {
				authError(w, err)
				return
			}
			switch out.Code {
			case "unavailable":
				failure(w, 503, "unavailable")
			case "unsafe", "changed":
				failure(w, 409, out.Code)
			default:
				respond(w, 200, map[string]any{"data": out})
			}
			return
		case r.URL.Path == "/api/services":
			var q struct {
				services.Request
				Password string `json:"password"`
				Confirm  string `json:"confirmTarget"`
			}
			if r.URL.RawQuery != "" || r.URL.ForceQuery || !decodeBody(r, &q, 8192) {
				authError(w, auth.Invalid)
				return
			}
			if s.ObservationOnly && q.Action != "list" && q.Action != "detail" {
				authError(w, auth.Forbidden)
				return
			}
			out, err := s.Services(ctx, token, source, q.Password, q.Confirm, q.Request)
			if err != nil {
				authError(w, err)
				return
			}
			switch out.Code {
			case "unavailable":
				failure(w, 503, "unavailable")
			case "unsafe", "changed":
				failure(w, 409, out.Code)
			default:
				respond(w, 200, map[string]any{"data": out})
			}
			return
		case r.URL.Path == "/api/identities":
			var q struct {
				identities.Request
				ID       *int   `json:"id"`
				Password string `json:"password"`
				Confirm  string `json:"confirmTarget"`
			}
			if r.URL.RawQuery != "" || r.URL.ForceQuery || !decodeBody(r, &q, 8192) {
				authError(w, auth.Invalid)
				return
			}
			if q.ID != nil {
				if *q.ID == 0 {
					authError(w, auth.Invalid)
					return
				}
				q.Request.ID = *q.ID
			}
			if s.ObservationOnly && q.Action != "list" {
				authError(w, auth.Forbidden)
				return
			}
			out, err := s.Identities(ctx, token, source, q.Password, q.Confirm, q.Request)
			if err != nil {
				authError(w, err)
				return
			}
			if out.Code == "unavailable" {
				failure(w, 503, "unavailable")
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/shares":
			var q struct {
				shares.Request
				Password string `json:"password"`
			}
			if r.URL.RawQuery != "" || r.URL.ForceQuery || !decodeBody(r, &q, 8192) {
				authError(w, auth.Invalid)
				return
			}
			if s.ObservationOnly && q.Action != "list" {
				authError(w, auth.Forbidden)
				return
			}
			out, err := s.Share(ctx, token, source, q.Password, q.Request)
			if err != nil {
				authError(w, err)
				return
			}
			if out.Code == "unavailable" {
				failure(w, 503, "unavailable")
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/remotes":
			var q struct {
				remotes.Request
				Password string `json:"password"`
				Confirm  string `json:"confirmTarget"`
			}
			if r.URL.RawQuery != "" || r.URL.ForceQuery || !decodeBody(r, &q, 64<<10) {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.Remote(ctx, token, source, q.Password, q.Confirm, q.Request)
			if err != nil {
				authError(w, err)
				return
			}
			if out.Code != "ok" && out.Code != "preview" {
				status := 409
				if out.Code == "unknown" || out.Code == "unavailable" {
					status = 503
				}
				failure(w, status, "remote_"+out.Code)
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/zfs/volumes":
			var q zfs.VolumeRequest
			if r.URL.RawQuery != "" || r.URL.ForceQuery || !credentials(r, &q) {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.Volume(ctx, token, q)
			if err != nil {
				authError(w, err)
				return
			}
			if out.Code != "ok" {
				status := 409
				if out.Code == "unknown" || out.Code == "unavailable" {
					status = 503
				}
				failure(w, status, "zvol_"+out.Code)
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/zfs/snapshots/restore":
			var q auth.RestoreChange
			if r.URL.RawQuery != "" || !decodeBody(r, &q, 256<<10) {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.Restore(ctx, token, source, q)
			if err != nil {
				authError(w, err)
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/zfs/snapshots/create":
			var q auth.SnapshotChange
			if r.URL.RawQuery != "" || !decodeBody(r, &q, 256<<10) {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.CreateSnapshot(ctx, token, q)
			if err != nil {
				authError(w, err)
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/zfs/delete":
			var q auth.DatasetChange
			if r.URL.RawQuery != "" || !decodeBody(r, &q, 256<<10) {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.DeleteDataset(ctx, token, source, q)
			if err != nil {
				authError(w, err)
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/mounts":
			var q disks.MountRequest
			if !credentials(r, &q) {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.Mount(ctx, token, q)
			if err != nil {
				authError(w, err)
				return
			}
			if out.Code != "ok" && out.Code != "partial" {
				status := 503
				if out.Code == "unsafe" || out.Code == "changed" {
					status = 409
				}
				respond(w, status, map[string]any{"error": map[string]any{"code": "fs_" + out.Code, "mounts": out}})
				return
			}
			respond(w, 200, map[string]any{"data": out})
			return
		case r.URL.Path == "/api/tasks/editor":
			var q auth.TaskChange
			if !decodeBody(r, &q, 256<<10) {
				authError(w, auth.Invalid)
				return
			}
			out, err := s.TaskEditor(ctx, token, source, q)
			if err != nil {
				authError(w, err)
				return
			}
			if out.Code != "ok" {
				status := 400
				switch out.Code {
				case "conflict", "unsafe", "service_changed", "timer_changed", "script_changed":
					status = 409
				case "removed", "restored", "unknown", "unavailable":
					status = 503
				}
				if q.Action == "import" && out.Report != nil && (out.Code == "unknown" || out.Code == "restored") {
					respond(w, status, map[string]any{"error": map[string]any{"code": "editor_" + out.Code, "report": out.Report}})
					return
				}
				failure(w, status, "editor_"+out.Code)
				return
			}
			respondEditor(w, out)
			return
		case r.URL.Path == "/api/dashboard":
			if r.Method == "GET" {
				data, err := s.Dashboard(ctx, token)
				if err != nil {
					authError(w, err)
					return
				}
				respond(w, 200, map[string]any{"data": data})
				return
			}
			var m auth.DashboardLayout
			if !credentials(r, &m) {
				authError(w, auth.Invalid)
				return
			}
			if err := s.ChangeDashboard(ctx, token, m); err != nil {
				authError(w, err)
				return
			}
			ok("status", "ok")
			return
		case r.URL.Path == "/api/navigation":
			if r.Method == "GET" {
				data, err := s.Navigation(ctx, token)
				if err != nil {
					authError(w, err)
					return
				}
				respond(w, 200, map[string]any{"data": data})
				return
			}
			var m auth.NavigationChange
			if !credentials(r, &m) {
				authError(w, auth.Invalid)
				return
			}
			if err := s.ChangeNavigation(ctx, token, m); err != nil {
				authError(w, err)
				return
			}
			ok("status", "ok")
			return
		case r.URL.Path == "/api/events":
			events(w, r, s, token)
			return
		case r.URL.Path == "/api/operations":
			data, err := s.Operations(ctx, token, r.URL.Query().Get("before"))
			if err != nil {
				authError(w, err)
				return
			}
			respond(w, 200, map[string]any{"data": data})
			return
		case chi.URLParam(r, "id") != "":
			if err = s.CancelScan(ctx, token, chi.URLParam(r, "id")); err != nil {
				authError(w, err)
				return
			}
			ok("status", "ok")
			return
		case r.URL.Path == "/api/packages/upgrade":
			var input auth.UpgradeInput
			if r.URL.RawQuery != "" || !decodeBody(r, &input, 64<<10) {
				authError(w, auth.Invalid)
				return
			}
			state, err := s.Upgrade(ctx, token, source, input)
			if err != nil {
				authError(w, err)
				return
			}
			respond(w, 200, map[string]any{"data": state})
			return
		case r.URL.Path == "/api/packages":
			var req *packages.Request
			if r.Method == "POST" {
				req = new(packages.Request)
			}
			if r.URL.RawQuery != "" || req != nil && !decodeBody(r, req, 256<<10) {
				authError(w, auth.Invalid)
				return
			}
			state, err := s.Packages(ctx, token, req)
			if err != nil {
				authError(w, err)
				return
			}
			respond(w, 200, map[string]any{"data": state})
			return
		case r.URL.Path == "/api/environment":
			if r.Method == "POST" {
				id, err := s.Submit(ctx, token, scanner.Read)
				if err != nil {
					authError(w, err)
					return
				}
				respond(w, 202, map[string]any{"data": map[string]string{"id": id}})
				return
			}
			user, err := s.Observe(ctx, token, false)
			if err != nil {
				authError(w, err)
				return
			}
			data, err := scanner.Read(ctx, user.Role == "admin", nil)
			if err != nil {
				authError(w, err)
				return
			}
			respond(w, 200, map[string]any{"data": data})
			return
		case r.Method == "GET":
			var data any
			switch r.URL.Path {
			case "/api/protection":
				if _, err = s.Observe(ctx, token, false); err != nil {
					break
				}
				if r.URL.RawQuery != "" {
					err = auth.Invalid
					break
				}
				var readErr error
				data, readErr = s.ProtectionOverview(ctx, inventory, poolsRead)
				if _, err = s.Observe(ctx, token, false); err == nil && readErr != nil {
					failure(w, 503, "unavailable")
					return
				}
			case "/api/dashboard/stopped":
				if _, err = s.Observe(ctx, token, true); err != nil {
					break
				}
				if r.URL.RawQuery != "" {
					err = auth.Invalid
					break
				}
				names, readErr := s.StoppedAlerts(ctx)
				if _, err = s.Observe(ctx, token, true); err == nil && (readErr != nil || names == nil) {
					failure(w, 503, "unavailable")
					return
				}
				data = names
			case "/api/tasks/failures":
				if _, err = s.Observe(ctx, token, false); err != nil {
					break
				}
				if r.URL.RawQuery != "" {
					err = auth.Invalid
					break
				}
				a := s.TaskArchive
				if a.Read == nil {
					failure(w, 503, "unavailable")
					return
				}
				var readErr error
				data, readErr = a.RecentFailures(ctx)
				if _, err = s.Observe(ctx, token, false); err == nil && readErr != nil {
					failure(w, 503, "unavailable")
					return
				}
			case "/api/tasks/history", "/api/tasks/logs":
				admin := r.URL.Path == "/api/tasks/logs"
				if _, err = s.Observe(ctx, token, admin); err != nil {
					break
				}
				q, bad := url.ParseQuery(r.URL.RawQuery)
				timer, id := q.Get("timer"), q.Get("id")
				if bad != nil || len(q["timer"]) != 1 || !tasks.Valid(timer, id) || (admin && (len(q) != 2 || len(q["id"]) != 1 || id == "")) || (!admin && len(q) != 1) {
					err = auth.Invalid
					break
				}
				a := s.TaskArchive
				if a.Read == nil {
					failure(w, 503, "unavailable")
					return
				}
				var readErr error
				if admin {
					data, readErr = a.Logs(ctx, timer, id)
				} else {
					data, readErr = a.History(ctx, timer)
				}
				if _, err = s.Observe(ctx, token, admin); err == nil && readErr != nil {
					if readErr == tasks.ErrTarget {
						failure(w, 404, "not_found")
					} else {
						failure(w, 503, "unavailable")
					}
					return
				}
			case "/api/zfs/monitor":
				if _, err = s.Observe(ctx, token, true); err != nil {
					break
				}
				if r.URL.RawQuery != "" {
					err = auth.Invalid
					break
				}
				if monitorRead == nil {
					failure(w, 503, "unavailable")
					return
				}
				data = monitorRead(ctx)
				_, err = s.Observe(ctx, token, true)
			case "/api/zfs/pools":
				if _, err = s.Observe(ctx, token, false); err != nil {
					break
				}
				if r.URL.RawQuery != "" {
					err = auth.Invalid
					break
				}
				if poolsRead == nil {
					failure(w, 503, "unavailable")
					return
				}
				var readErr error
				data, readErr = poolsRead(ctx)
				if _, err = s.Observe(ctx, token, false); err == nil && readErr != nil {
					failure(w, 503, "unavailable")
					return
				}
			case "/api/zfs/datasets":
				user, check := s.Observe(ctx, token, false)
				if check != nil {
					err = check
					break
				}
				if r.URL.RawQuery != "" {
					err = auth.Invalid
					break
				}
				if datasetsRead == nil {
					failure(w, 503, "unavailable")
					return
				}
				admin := user.Role == "admin"
				var readErr error
				data, readErr = datasetsRead(ctx, admin)
				_, err = s.Observe(ctx, token, admin)
				if err == nil && readErr != nil {
					failure(w, 503, "unavailable")
					return
				}
			case "/api/disks/history":
				if r.URL.RawQuery != "" {
					err = auth.Invalid
					break
				}
				data, err = s.SmartHistory(ctx, token)
			case "/api/disks":
				user, check := s.Observe(ctx, token, false)
				if check != nil {
					err = check
					break
				}
				if r.URL.RawQuery != "" {
					err = auth.Invalid
					break
				}
				if disksRead == nil {
					failure(w, 503, "unavailable")
					return
				}
				admin := user.Role == "admin"
				var readErr error
				v, readErr := disksRead(ctx, admin)
				if live != nil {
					live.DiskHealth(&v)
				}
				data = v
				_, err = s.Observe(ctx, token, admin)
				if err == nil && readErr != nil {
					failure(w, 503, "unavailable")
					return
				}
			case "/api/tasks":
				schedules := r.URL.Query().Get("schedules") == "true"
				if _, err = s.Observe(ctx, token, schedules); err == nil {
					if schedules {
						s.ResetSchedule(token)
					}
					if inventory == nil {
						failure(w, 503, "unavailable")
						return
					}
					var readErr error
					data, readErr = inventory(ctx)
					_, err = s.Observe(ctx, token, schedules)
					if err == nil && readErr != nil {
						failure(w, 503, "unavailable")
						return
					}
				}
			case "/api/monitor/history":
				if _, err = s.Observe(ctx, token, false); err == nil {
					from, e1 := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
					to, e2 := strconv.ParseInt(r.URL.Query().Get("to"), 10, 64)
					if e1 != nil || e2 != nil || from < 0 || to <= from || to-from > 365*86400000 {
						authError(w, auth.Invalid)
						return
					}
					if live == nil {
						failure(w, 503, "unavailable")
						return
					}
					data, err = live.History(ctx, from, to)
					if err != nil {
						failure(w, 503, "unavailable")
						return
					}
					_, err = s.Observe(ctx, token, false)
				}
			case "/api/network", "/api/network/listeners":
				admin := r.URL.Path == "/api/network/listeners"
				if _, err = s.Observe(ctx, token, admin); err != nil {
					break
				}
				if origins := r.Header.Values("Origin"); len(origins) > 0 && (len(origins) != 1 || origins[0] != r.URL.Scheme+"://"+r.Host) {
					err = auth.Forbidden
					break
				}
				if r.URL.RawQuery != "" {
					err = auth.Invalid
					break
				}
				var readErr error
				if admin && netRead.Listeners != nil {
					data, readErr = netRead.Listeners(ctx)
				} else if !admin && netRead.Status != nil {
					data, readErr = netRead.Status(ctx)
				} else {
					failure(w, 503, "unavailable")
					return
				}
				if _, err = s.Observe(ctx, token, admin); err == nil && readErr != nil {
					failure(w, 503, "unavailable")
					return
				}
			case "/api/dashboard/sensors":
				if _, err = s.Observe(ctx, token, false); err != nil {
					break
				}
				if r.URL.RawQuery != "" {
					err = auth.Invalid
					break
				}
				if live == nil {
					failure(w, 503, "unavailable")
					return
				}
				data = live.CachedSensors()
				_, err = s.Observe(ctx, token, false)
			case "/api/monitor":
				if _, err = s.Observe(ctx, token, false); err == nil {
					if live == nil {
						failure(w, 503, "unavailable")
						return
					}
					data, err = live.Read(ctx)
				}
			case "/api/settings/export":
				data, err = s.ExportSettings(ctx, token)
			case "/api/settings":
				data, err = s.Settings(ctx, token)
			case "/api/alerts":
				data, err = s.Alerts(ctx, token)
			case "/api/channels":
				data, err = s.Channels(ctx, token)
			case "/api/accounts":
				data, err = s.Accounts(ctx, token)
			case "/api/audit", "/api/notifications", "/api/deliveries":
				var before int64
				if r.URL.Query().Has("before") {
					before, err = strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
					if err != nil || before <= 0 {
						s.Reject(ctx, token, auth.Invalid)
						authError(w, auth.Invalid)
						return
					}
				}
				switch r.URL.Path {
				case "/api/notifications":
					data, err = s.Inbox(ctx, token, before)
				case "/api/deliveries":
					data, err = s.Deliveries(ctx, token, before)
				default:
					data, err = s.Audit(ctx, token, before)
				}
			default:
				if r.URL.Query().Get("observe") == "true" {
					user, e := s.Observe(ctx, token, false)
					data, err = sessionData(user), e
				} else {
					user, e := s.Current(ctx, token)
					data, err = sessionData(user), e
					if err == nil {
						s.ResetDrill(token)
					}
				}
			}
			if err != nil {
				authError(w, err)
				return
			}
			respond(w, 200, map[string]any{"data": data})
			return
		case r.URL.Path == "/api/settings/confirm":
			var m struct {
				ID string `json:"id"`
			}
			if !credentials(r, &m) {
				s.Reject(ctx, token, auth.Invalid)
				authError(w, auth.Invalid)
				return
			}
			if err = s.ConfirmAccess(ctx, token, m.ID); err != nil {
				authError(w, err)
				return
			}
			ok("status", "ok")
			return
		case r.URL.Path == "/api/settings":
			var m auth.SettingsChange
			if !credentials(r, &m) {
				s.Reject(ctx, token, auth.Invalid)
				authError(w, auth.Invalid)
				return
			}
			pending, err := s.SaveSettings(ctx, token, source, m)
			if pending != nil {
				respond(w, 200, map[string]any{"data": map[string]any{"status": "pending", "pending": pending}})
				return
			}
			if err != nil {
				authError(w, err)
				return
			}
			ok("status", "ok")
			return
		case r.URL.Path == "/api/channels":
			var m auth.ChannelChange
			if !credentials(r, &m) {
				s.Reject(ctx, token, auth.Invalid)
				authError(w, auth.Invalid)
				return
			}
			result, err := s.ChangeChannel(ctx, token, m)
			if err != nil {
				authError(w, err)
				return
			}
			respond(w, 200, map[string]any{"data": result})
			return
		case r.URL.Path == "/api/accounts":
			var m auth.Mutation
			if !credentials(r, &m) {
				s.Reject(ctx, token, auth.Invalid)
				authError(w, auth.Invalid)
				return
			}
			if err = s.Manage(ctx, token, source, m); err != nil {
				authError(w, err)
				return
			}
			ok("status", "ok")
			return
		case r.Method == "DELETE":
			err = s.Logout(ctx, token)
		case r.URL.Path == "/api/password":
			var body struct {
				Password string `json:"password"`
				Next     string `json:"newPassword"`
			}
			if !credentials(r, &body) || body.Password == "" || body.Next == "" {
				s.Reject(ctx, token, auth.Invalid)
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
				s.Reject(ctx, token, auth.Invalid)
				authError(w, auth.Invalid)
				return
			}
			value, err := s.Login(ctx, body.Username, body.Password, source)
			if err != nil {
				authError(w, err)
				return
			}
			user, err := s.Current(ctx, value)
			if err != nil {
				authError(w, err)
				return
			}
			set(value, 0)
			respond(w, 200, map[string]any{"data": sessionData(user)})
			return
		}
		if err != nil {
			authError(w, err)
			return
		}
		set("", -1)
		ok("status", "ok")
	}
	r.Get("/api/dashboard", handler)
	r.Post("/api/dashboard", handler)
	r.Get("/api/navigation", handler)
	r.Post("/api/navigation", handler)
	r.Get("/api/events", handler)
	r.Get("/api/operations", handler)
	r.Post("/api/operations/{id}/cancel", handler)
	r.Get("/api/disks", handler)
	r.Get("/api/disks/history", handler)
	r.Get("/api/zfs/monitor", handler)
	r.Get("/api/zfs/pools", handler)
	r.Post("/api/disks/check", handler)
	r.Post("/api/zfs/transfer", handler)
	r.Post("/api/zfs/encryption", handler)
	r.Post("/api/zfs/create", handler)
	r.Post("/api/disks/initialize", handler)
	r.Post("/api/zfs/replace", handler)
	r.Post("/api/zfs/properties", handler)
	r.Post("/api/power", handler)
	r.Post("/api/directories", handler)
	r.Post("/api/transfer", handler)
	r.Post("/api/processes", handler)
	r.Post("/api/services", handler)
	r.Post("/api/identities", handler)
	r.Post("/api/shares", handler)
	r.Post("/api/remotes", handler)
	r.Post("/api/zfs/volumes", handler)
	r.Post("/api/zfs/snapshots/restore", handler)
	r.Post("/api/zfs/snapshots/create", handler)
	r.Post("/api/zfs/delete", handler)
	r.Post("/api/mounts", handler)
	r.Get("/api/zfs/snapshots", handler)
	r.Get("/api/zfs/datasets", handler)
	r.Get("/api/tasks", handler)
	r.Post("/api/backups", handler)
	r.Post("/api/journal", handler)
	r.Get("/api/protection", handler)
	r.Post("/api/protection", handler)
	r.Get("/api/dashboard/stopped", handler)
	r.Get("/api/dashboard/sensors", handler)
	r.Get("/api/tasks/failures", handler)
	r.Get("/api/tasks/history", handler)
	r.Get("/api/tasks/logs", handler)
	r.Post("/api/tasks/editor", handler)
	r.Get("/api/monitor/history", handler)
	r.Get("/api/network", handler)
	r.Get("/api/network/listeners", handler)
	r.Get("/api/monitor", handler)
	r.Post("/api/monitor", handler)
	r.Get("/api/packages", handler)
	r.Post("/api/packages", handler)
	r.Post("/api/packages/upgrade", handler)
	r.Get("/api/environment", handler)
	r.Post("/api/environment", handler)
	r.Get("/api/accounts", handler)
	r.Post("/api/accounts", handler)
	r.Get("/api/notifications", handler)
	r.Post("/api/notifications", handler)
	r.Get("/api/deliveries", handler)
	r.Get("/api/alerts", handler)
	r.Post("/api/alerts", handler)
	r.Get("/api/channels", handler)
	r.Post("/api/channels", handler)
	r.Get("/api/audit", handler)
	r.Get("/api/settings", handler)
	r.Get("/api/settings/export", handler)
	r.Post("/api/settings", handler)
	r.Post("/api/settings/confirm", handler)
	r.Get("/api/csrf", handler)
	r.Get("/api/session", handler)
	r.Post("/api/session", handler)
	r.Delete("/api/session", handler)
	r.Post("/api/password", handler)
}

func respondEditor(w http.ResponseWriter, out tasks.Result) {
	if out.Users == nil {
		out.Users = []string{}
	}
	if out.Times == nil {
		out.Times = []string{}
	}
	respond(w, 200, map[string]any{"data": out})
}

// 默认拒绝新增写接口。复用 POST 查询的模块在强类型解码后再检查动作。
func observation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" || r.Method == "HEAD" || r.URL.Path == "/api/session" {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == "POST" {
			switch r.URL.Path {
			case "/api/identities", "/api/services", "/api/processes", "/api/shares", "/api/journal":
				next.ServeHTTP(w, r)
				return
			}
		}
		failure(w, 403, "forbidden")
	})
}
