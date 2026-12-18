package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"qishu/internal/modules/processes"
	"qishu/internal/modules/services"
	"reflect"
	"strings"
	"testing"
	"time"

	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/database/schema"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/directories"
	"qishu/internal/modules/disks"
	"qishu/internal/modules/environment"
	"qishu/internal/modules/identities"
	"qishu/internal/modules/monitor"
	"qishu/internal/modules/network"
	"qishu/internal/modules/power"
	"qishu/internal/modules/tasks"
	"qishu/internal/modules/zfs"
)

const fileWrite = `{"action":"newFile","path":"/srv/data","destination":"note","revision":"abcdefghijklmnopqrstuvwxyz","identity":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`

func TestAuthentication(t *testing.T) {
	db, err := database.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := config.Config{Mode: "native", IdleSeconds: 7200, LifetimeSeconds: 604800, FailureLimit: 1}
	s := auth.New(db, c)
	h := Access(c, New(nil, s, environment.New("mock"), monitor.New("mock"), tasks.New("mock"), disks.New("mock"), zfs.New("mock"), zfs.NewDatasets("mock", nil), zfs.NewMonitor("mock", nil, nil), network.Reader{}))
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
	call("POST", "directories", fileWrite, 401, "unauthorized")
	call("POST", "password", change, 401, "unauthorized")
	if err = s.Admin(t.Context(), "test", "synthetic", false); err != nil {
		t.Fatal(err)
	}
	origin = "https://example.invalid"
	call("POST", "power", `{"action":"reboot"}`, 403, "forbidden")
	call("POST", "session", login, 403, "forbidden")
	origin = host
	call("POST", "session", login, 200, "")
	origin = "https://example.invalid"
	call("POST", "directories", fileWrite, 403, "forbidden")
	call("GET", "network/listeners", "", 403, "forbidden")
	call("POST", "alerts", "{}", 403, "forbidden")
	origin = host
	call("GET", "network", "", 503, "unavailable")
	call("POST", "directories", fileWrite, 403, "forbidden")
	call("POST", "power", `{"action":"poweroff"}`, 403, "forbidden")
	call("POST", "password", change, 403, "forbidden")
	call("POST", "packages", `{"action":"refresh"}`, 403, "forbidden")
	call("POST", "alerts", "{}", 403, "forbidden")
	call("POST", "packages/upgrade", `{}`, 403, "forbidden")
	call("GET", "csrf", "", 200, "")
	origin = ""
	call("POST", "packages", `{"action":"refresh"}`, 403, "forbidden")
	call("POST", "packages/upgrade", `{}`, 403, "forbidden")
	call("POST", "directories", fileWrite, 403, "forbidden")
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
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if os.Chmod(dir, 0700) != nil || os.WriteFile(path, []byte("{}"), 0600) != nil {
		t.Fatal("fixture")
	}
	t.Setenv("QISHU_CONFIG", path)
	t.Setenv("QISHU_MODE", "native")
	t.Setenv("QISHU_LISTEN", "")
	t.Setenv("QISHU_DATA_DIR", dir)
	c, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	s := auth.New(db, c)
	if err = s.Admin(ctx, "owner", "synthetic-secret", false); err != nil {
		t.Fatal(err)
	}
	live := monitor.New("mock")
	seed := monitor.New("mock")
	closeHistory := seed.StartHistory(dir)
	sample, err := seed.Read(ctx)
	closeHistory()
	if err != nil || sample.HistoryFailed {
		t.Fatal("seed history", err)
	}
	at := sample.Points[0].At
	defer live.StartHistory(dir)()
	readTimers := tasks.New("mock")
	readDisks := disks.New("mock")
	var token, csrf string
	revokeNetwork := false
	netRead := network.Reader{Status: func(context.Context) (network.Status, error) {
		return network.Status{Interfaces: []network.Interface{{Name: "eth0", Index: 1}}}, nil
	}, Listeners: func(context.Context) ([]network.Listener, error) {
		if revokeNetwork {
			if err := s.Logout(ctx, token); err != nil {
				t.Fatal(err)
			}
		}
		return []network.Listener{{Protocol: "tcp", Local: "*:80", Processes: "privateProcess"}}, nil
	}}
	readMonitor := zfs.NewMonitor("mock", nil, nil)
	readPools := zfs.New("mock")
	readDatasets := zfs.NewDatasets("mock", nil)
	h := Access(c, New(nil, s, environment.New("mock"), live, func(ctx context.Context) (tasks.Inventory, error) { return readTimers(ctx) }, func(ctx context.Context, admin bool) (disks.Inventory, error) { return readDisks(ctx, admin) }, func(ctx context.Context) (zfs.Inventory, error) { return readPools(ctx) }, func(ctx context.Context, admin bool) (zfs.Datasets, error) { return readDatasets(ctx, admin) }, func(ctx context.Context) zfs.Monitoring { return readMonitor(ctx) }, netRead))
	const host = "https://127.0.0.1"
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
		for _, secret := range []string{token, "synthetic-secret", "samba-private", "reader-secret", "$2a$", csrf} {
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
	call("network/listeners", "", 401, "unauthorized")
	call("zfs/monitor", "", 401, "unauthorized")
	call("monitor/history?from=0&to=1000", "", 401, "unauthorized")
	call("monitor", "", 401, "unauthorized")
	call("dashboard/sensors", "", 401, "unauthorized")
	call("tasks/failures", "", 401, "unauthorized")
	call("dashboard/stopped", "", 401, "unauthorized")
	call("dashboard", "", 401, "unauthorized")
	call("navigation", "", 401, "unauthorized")
	call("packages", "", 401, "unauthorized")
	call("environment", "", 401, "unauthorized")
	call("audit", "", 401, "unauthorized")
	call("settings", "", 401, "unauthorized")
	call("settings/export", "", 401, "unauthorized")
	call("settings/confirm", `{"id":"trial"}`, 403, "forbidden")
	login("owner", "synthetic-secret")
	call("power", `{"action":"scheduleReboot"}`, 400, "invalid_request")
	call("power", `{"action":"cancelPlan","planId":"wrong"}`, 400, "invalid_request")
	call("power", `{"action":"cancelPlan","source":"logind","planId":"`+strings.Repeat("a", 64)+`"}`, 400, "invalid_request")
	call("power", `{"action":"cancelExternal"}`, 400, "invalid_request")
	call("power", `{"action":"reboot","at":123}`, 400, "invalid_request")
	call("power", `{"action":"halt"}`, 400, "invalid_request")
	call("power", `{"action":"reboot","args":"--force"}`, 400, "invalid_request")
	call("power", `{"action":"poweroff"}`, 503, "unavailable")
	boot := strings.Repeat("a", 64)
	powerCalls := 0
	s.PowerOperation = func(_ context.Context, f power.Frame) power.Result {
		if !f.Valid() {
			t.Fatal("invalid frame")
		}
		if f.Query.Action == "status" {
			return power.Result{Code: "status", Host: "guest", Boot: boot}
		}
		powerCalls++
		return power.Result{Code: "accepted"}
	}
	changePower := `{"action":"reboot","host":"guest","boot":"` + boot + `","ticket":"` + strings.Repeat("b", 64) + `","confirmed":true,"confirmTarget":"guest","password":"synthetic-secret"}`
	call("power", strings.Replace(changePower, "guest", "other", 1), 400, "confirmation_required")
	call("power", strings.Replace(changePower, "synthetic-secret", "wrong-password", 1), 401, "invalid_credentials")
	call("power", changePower, 200, "accepted")
	call("power", `{"action":"status"}`, 200, "sameBoot")
	boot = strings.Repeat("c", 64)
	call("power", `{"action":"status"}`, 200, "newBoot")
	if powerCalls != 1 {
		t.Fatal(powerCalls)
	}
	auditPower := call("audit", "", 200, "powerAccepted")
	if !strings.Contains(auditPower, "pending") || strings.Contains(auditPower, strings.Repeat("b", 64)) {
		t.Fatal("power audit")
	}

	call("disks", "", 200, "fingerprint")
	call("zfs/pools", "", 200, "demo")
	call("network/listeners", "", 200, "privateProcess")
	call("network/listeners?pid=1", "", 400, "invalid_request")
	call("network", "{}", 405, "method_not_allowed")
	call("zfs/monitor", "", 200, "unavailable")
	call("events?topic=zfsMonitor", "", 400, "invalid_request")
	call("zfs/monitor?pool=test", "", 400, "invalid_request")
	call("zfs/monitor", "{}", 405, "method_not_allowed")
	checkDisk := `{"name":"sda","fingerprint":"` + strings.Repeat("a", 64) + `","confirmed":true,"ticket":"fake"}`
	call("disks/check", checkDisk, 200, "unavailable")
	call("disks/check", `{"test":"long",`+checkDisk[1:], 200, "unavailable")
	call("disks/check", `{"test":"abort",`+checkDisk[1:], 400, "invalid_request")
	call("disks/check", `{"confirmed":true}`, 400, "invalid_request")
	call("mounts", `{"action":"mount","device":"sdb","path":"/mnt/../etc"}`, 400, "invalid_request")
	call("mounts", `{"action":"mount","device":"sdb","path":"/mnt/data","confirmed":true}`, 400, "invalid_request")
	directory := `{"path":"/srv/private-data","action":"adjust","mode":"0020","remove":"0000","confirmed":true,"ticket":"abcdefghijklmnopqrstuvwxyz"}`
	call("directories", `{"action":"inspect","path":"/etc"}`, 400, "invalid_request")
	call("directories", `{"action":"inspect","path":"/srv/data","admin":true}`, 400, "invalid_request")
	call("directories", `{"action":"roots","path":""}`, 200, `"code":"ok"`)
	call("directories", `{"action":"browse","path":"/srv/data","revision":"abcdefghijklmnopqrstuvwxyz","proof":"fake"}`, 400, "invalid_request")
	call("directories", `{"action":"browse","path":"/srv/data","revision":"abcdefghijklmnopqrstuvwxyz"}`, 403, "forbidden")
	search := `{"action":"search","path":"/srv/data","revision":"abcdefghijklmnopqrstuvwxyz","identity":"` + strings.Repeat("a", 64) + `","`
	call("directories", search+`filter":{}}`, 400, "invalid_request")
	call("directories", search+`confirmed":true,"filter":{"minSize":1,"maxSize":0}}`, 400, "invalid_request")
	call("directories", search+`confirmed":true,"filter":{}}`, 403, "forbidden")
	call("directories", directory, 503, "unavailable")
	s.DirectoryOperation = func(_ context.Context, f directories.Frame) directories.Result {
		if !f.Valid() || !f.Query.Confirmed {
			t.Fatal("invalid authorization")
		}
		return directories.Result{Code: "partial"}
	}
	call("directories", directory, 200, `"code":"partial"`)
	call("directories", fileWrite, 403, "forbidden")
	recursive := strings.TrimSuffix(directory, "}") + `,"scope":"directories"`
	call("directories", recursive+"}", 400, "confirmation_required")
	call("directories", recursive+`,"target":"/srv/private-data","step":true}`, 400, "invalid_request")
	call("directories", recursive+`,"confirm":"/other","password":"synthetic-secret"}`, 400, "confirmation_required")
	directoryConfirmed := recursive + `,"confirm":"/srv/private-data","password":"synthetic-secret"}`
	call("directories", directoryConfirmed, 200, `"code":"partial"`)
	log := call("audit", "", 200, "directory_adjust")
	if strings.Contains(log, "synthetic-secret") || !strings.Contains(log, "directory_recursive") {
		t.Fatal("recursive audit")
	}
	if strings.Contains(log, "private-data") || strings.Contains(log, "abcdefghijklmnopqrstuvwxyz") || !strings.Contains(log, `"result":"partial"`) || !strings.Contains(log, `"result":"pending"`) {
		t.Fatal("directory audit")
	}
	call("services", `{"action":"list","admin":true}`, 400, "invalid_request")
	call("services", `{"action":"start","name":"../bad.service"}`, 400, "invalid_request")
	for _, path := range []string{"services", "processes"} {
		for _, badOrigin := range []bool{false, true} {
			r := httptest.NewRequest(http.MethodPost, host+"/api/"+path, strings.NewReader(`{"action":"list"}`))
			r.RemoteAddr = "127.0.0.1:1234"
			r.AddCookie(&http.Cookie{Name: "__Host-qishu", Value: token})
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", host)
			if badOrigin {
				r.Header.Set("Origin", "https://outside.invalid")
				r.Header.Set("X-CSRF-Token", csrf)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 403 {
				t.Fatalf("%s origin or csrf: %d", path, w.Code)
			}
		}
	}
	for _, code := range []string{"unsafe", "changed"} {
		s.ProcessOperation = func(context.Context, processes.Frame) processes.Result {
			return processes.Result{Code: code}
		}
		call("processes", `{"action":"terminate","pid":42,"start":100,"identity":"`+strings.Repeat("a", 64)+`"}`, 409, `"error":{"code":"`+code+`"}`)
	}
	s.ProcessOperation = func(_ context.Context, f processes.Frame) processes.Result {
		if !f.Valid() {
			t.Fatal(f)
		}
		return processes.Result{Code: "ok", Rows: []processes.Row{{RSS: 1024, Detail: &processes.Detail{Name: "privateProcess"}}}}
	}
	force := `{"action":"force","pid":42,"start":100,"identity":"` + strings.Repeat("a", 64) + `","confirmed":true,"ticket":"AAAAAAAAAAAAAAAAAAAAAAAAAA"`
	call("processes", `{"action":"summary","admin":true}`, 400, "invalid_request")
	call("processes", force+"}", 400, "confirmation_required")
	call("processes", force+`,"confirmTarget":"42@101","password":"synthetic-secret"}`, 400, "confirmation_required")
	call("processes", force+`,"confirmTarget":"42@100","password":"synthetic-secret"}`, 200, `"code":"ok"`)
	processLog := call("audit", "", 200, "process_force")
	if !strings.Contains(processLog, "pending") || !strings.Contains(processLog, "42@100") || strings.Contains(processLog, "synthetic-secret") || strings.Contains(processLog, "AAAAAAAAAAAAAAAAAAAAAAAAAA") {
		t.Fatal("process audit")
	}
	s.ServiceOperation = func(_ context.Context, f services.Frame) services.Result {
		if !f.Valid() {
			t.Fatal(f)
		}
		return services.Result{Code: "ok"}
	}
	serviceChange := `{"action":"stop","name":"ssh.service","confirmed":true,"ticket":"AAAAAAAAAAAAAAAAAAAAAAAAAA"`
	call("services", serviceChange+"}", 400, "confirmation_required")
	call("services", serviceChange+`,"confirmTarget":"ssh.service","password":"synthetic-secret"}`, 200, `"code":"ok"`)
	originalOperation := s.ServiceOperation
	for _, code := range []string{"unsafe", "changed"} {
		s.ServiceOperation = func(context.Context, services.Frame) services.Result { return services.Result{Code: code} }
		call("services", `{"action":"stop","name":"sample.service"}`, 409, `"code":"`+code+`"`)
	}
	s.ServiceOperation = originalOperation
	auditServices := call("audit", "", 200, "service_stop")
	if !strings.Contains(auditServices, "pending") || strings.Contains(auditServices, "AAAAAAAAAAAAAAAAAAAAAAAAAA") {
		t.Fatal("service audit")
	}
	call("identities", `{"action":"list"}`, 503, "unavailable")
	call("identities", `{"action":"list","admin":true}`, 400, "invalid_request")
	call("identities", `{"action":"group","name":"family","id":0}`, 400, "invalid_request")
	call("identities", `{"action":"membership","name":"guest","id":1000,"primary":"family"}`, 503, "unavailable")
	identity := `{"action":"group","name":"family","ticket":"` + strings.Repeat("t", 26) + `"`
	call("identities", identity+"}", 400, "confirmation_required")
	call("identities", identity+`,"confirmTarget":"wrong","password":"synthetic-secret"}`, 400, "confirmation_required")
	call("identities", identity+`,"confirmTarget":"family","password":"synthetic-secret"}`, 503, "unavailable")
	s.IdentityOperation = func(_ context.Context, f identities.Frame) identities.Result {
		if !f.Valid() || f.Query.ID != 1050 || !f.Admin || f.Query.Name != "family" {
			t.Fatal("incorrect identity frame")
		}
		if f.Target == "" {
			return identities.Result{Code: "preview", ID: 1050, Reuse: true, Ticket: strings.Repeat("t", 26)}
		}
		return identities.Result{Code: "ok", ID: 1050}
	}
	call("identities", `{"action":"group","name":"family","id":1050}`, 200, `"reuse":true`)
	call("identities", identity+`,"id":1050,"confirmTarget":"family","password":"synthetic-secret"}`, 200, `"code":"ok"`)
	for _, action := range []string{"resetPassword", "enableLogin", "deleteGroup", "deleteUser", "membership"} {
		request := `{"action":"` + action + `","name":"family","id":1050,"ticket":"` + strings.Repeat("t", 26) + `"`
		if action == "resetPassword" {
			request += `,"linuxPassword":"synthetic-private"`
		}
		if action == "membership" {
			request += `,"primary":"photos"`
		}
		call("identities", request+"}", 400, "confirmation_required")
		call("identities", request+`,"confirmTarget":"family","password":"synthetic-secret"}`, 200, `"code":"ok"`)
	}
	samba := `{"action":"sambaPassword","name":"alex","id":1050,"sambaPassword":"samba-private","ticket":"` + strings.Repeat("x", 26) + `"`
	call("identities", samba+"}", 400, "confirmation_required")
	call("identities", samba+`,"linuxPassword":"synthetic-private"}`, 400, "invalid_request")
	call("identities", `{"action":"resetPassword","name":"alex","id":1050,"linuxPassword":"synthetic-private","sambaPassword":"samba-private"}`, 400, "invalid_request")
	call("identities", samba+`,"confirmTarget":"family","password":"synthetic-secret"}`, 400, "confirmation_required")
	s.IdentityOperation = func(_ context.Context, f identities.Frame) identities.Result {
		if !f.Valid() || !f.Admin || f.Target != "alex" || f.Query.SambaPassword != "samba-private" {
			t.Fatal("invalid Samba authorization")
		}
		return identities.Result{Code: "ok", Samba: "enabled"}
	}
	call("identities", samba+`,"confirmTarget":"alex","password":"synthetic-secret"}`, 200, `"samba":"enabled"`)
	call("audit", "", 200, "identity_sambaPassword")
	s.IdentityOperation = nil
	result := call("audit", "", 200, "identity_group")
	if strings.Contains(result, "synthetic-private") || !strings.Contains(result, "identity_resetPassword") || !strings.Contains(result, "pending") || !strings.Contains(result, "success") || strings.Contains(result, strings.Repeat("t", 26)) {
		t.Fatal("missing or unsafe audit")
	}
	managedSMB := `{"action":"shareCreate","share":{"revision":"` + strings.Repeat("6a", 32) + `","value":{"name":"privateBooks","shadow":"detect","path":"/srv/mybooks","readers":"alice","readOnly":true,"createMask":"0640","directoryMask":"0750","writers":"","inherit":false,"browseable":true,"comment":""}}`
	for _, path := range []string{dir, filepath.Dir(dir), filepath.Join(dir, "sub")} {
		call("shares", strings.Replace(managedSMB, "/srv/mybooks", path, 1)+"}", 403, "forbidden")
	}
	for _, proto := range []string{"smb", "nfs"} {
		list := `{"action":"` + proto + `History"}`
		preview := `{"action":"` + proto + `Restore","version":"314159"`
		confirm := preview + `,"confirmed":true,"ticket":"` + strings.Repeat("6c", 32) + `","confirmTarget":"314159"`
		call("shares", list, 503, "unavailable")
		call("shares", preview+"}", 503, "unavailable")
		call("shares", confirm+"}", 400, "confirmation_required")
		call("shares", confirm+`,"password":"synthetic-secret"}`, 503, "unavailable")
		if log := call("audit", "", 200, proto+"Restore"); strings.Contains(log, "314159") || strings.Contains(log, strings.Repeat("6c", 32)) || strings.Contains(log, "synthetic-secret") {
			t.Fatal("unsafe history audit")
		}
	}
	call("shares", managedSMB+"}", 503, "unavailable")
	managedSMB += `,"confirmed":true,"ticket":"` + strings.Repeat("6b", 32) + `","confirmTarget":"privateBooks"`
	call("shares", managedSMB+"}", 400, "confirmation_required")
	call("shares", managedSMB+`,"password":"synthetic-secret"}`, 503, "unavailable")
	if audit := call("audit", "", 200, "shareCreate"); strings.Contains(audit, "privateBooks") || strings.Contains(audit, "mybooks") || strings.Contains(audit, strings.Repeat("6b", 32)) {
		t.Fatal("unsafe share audit")
	}
	call("shares", `{"action":"preview"}`, 503, "unavailable")
	call("shares", `{"action":"preview","path":"/etc"}`, 400, "invalid_request")
	share := `{"action":"smb","confirmed":true,"ticket":"` + strings.Repeat("c6", 32) + `","confirmTarget":"/etc/samba/smb.conf"`
	call("shares", share+"}", 400, "confirmation_required")
	if log := call("audit", "", 200, "shareRequest"); strings.Contains(log, strings.Repeat("c6", 32)) || strings.Contains(log, "synthetic-secret") {
		t.Fatal("sensitive share audit")
	}
	call("shares", share+`,"password":"synthetic-secret"}`, 503, "unavailable")
	export := `{"action":"exportCreate","export":{"path":"/srv/private-export","version":"` + strings.Repeat("f", 64) + `","clients":[{"address":"192.0.2.29","async":true,"noRootSquash":true}]}`
	call("shares", export+"}", 503, "unavailable")
	call("shares", export+`,"share":{}}`, 400, "invalid_request")
	call("shares", managedSMB+`,"export":{},"password":"synthetic-secret"}`, 400, "confirmation_required")
	call("shares", strings.Replace(export, "192.0.2.29", "0.0.0.0/0", 1)+"}", 400, "invalid_request")
	export += `,"confirmed":true,"ticket":"` + strings.Repeat("b", 64) + `","confirmTarget":"/srv/private-export"`
	call("shares", export+"}", 400, "confirmation_required")
	call("shares", strings.Replace(export, "private-export", "different", 1)+`,"password":"synthetic-secret"}`, 400, "confirmation_required")
	call("shares", export+`,"password":"synthetic-secret"}`, 503, "unavailable")
	if log := call("audit", "", 200, "exportCreate"); strings.Contains(log, "private-export") || strings.Contains(log, "192.0.2.29") || strings.Contains(log, strings.Repeat("b", 64)) || strings.Contains(log, "synthetic-secret") {
		t.Fatal("sensitive export audit")
	}

	call("remotes", `{"action":"list"}`, 503, "remote_unavailable")
	transfer := `{"action":"transfer","name":"demo","mode":"sync","direction":"upload","local":"/srv/qishu-sync/data","path":"album","allowWake":true,"version":"` + strings.Repeat("a", 64) + `"`
	call("remotes", transfer+"}", 503, "remote_unavailable")
	confirmed := transfer + `,"confirmed":true,"ticket":"` + strings.Repeat("a", 64) + `"`
	call("remotes", confirmed+"}", 400, "confirmation_required")
	call("remotes", confirmed+`,"password":"synthetic-secret","confirmTarget":"demo:wrong"}`, 400, "confirmation_required")
	call("remotes", confirmed+`,"password":"synthetic-secret","confirmTarget":"demo:album"}`, 503, "remote_unavailable")
	call("remotes", `{"action":"test","name":"demo","confirmed":true,"ticket":"`+strings.Repeat("a", 64)+`","version":"`+strings.Repeat("a", 64)+`"}`, 400, "invalid_request")
	call("remotes", `{"action":"list","config":"x"}`, 400, "invalid_request")
	call("zfs/volumes?force=true", `{"action":"create","name":"tank/v","mib":1}`, 400, "invalid_request")
	call("zfs/volumes", `{"action":"grow","name":"tank/v","mib":1,"confirmed":true}`, 400, "invalid_request")
	call("zfs/volumes", `{"action":"create","name":"tank/../v","mib":1}`, 400, "invalid_request")
	call("zfs/volumes", `{"action":"grow","name":"tank/v","mib":1,"force":true}`, 400, "invalid_request")
	call("mounts", `{"action":"list","command":"bad"}`, 400, "invalid_request")
	call("disks/initialize", `{"change":{"name":"sda"}}`, 400, "invalid_request")
	call("zfs/encryption", `{"change":{"mode":"status","name":"tank/data"}}`, 400, "invalid_request")
	call("zfs/encryption", `{"change":{"mode":"status","name":"tank/data","allowWake":true}}`, 200, "unavailable")
	call("zfs/encryption", `{"change":{"mode":"create","name":"tank/data","allowWake":true},"passphrase":"synthetic"}`, 400, "invalid_request")
	call("zfs/transfer", `{"mode":"scan"}`, 400, "invalid_request")
	destroy := `{"mode":"destroy","allowWake":true,"name":"demo","id":"42"`
	call("zfs/transfer", destroy+`,"force":true}`, 400, "invalid_request")
	call("zfs/transfer", destroy+`,"password":"unused"}`, 400, "invalid_request")
	destroy += `,"confirmed":true,"ticket":"` + strings.Repeat("a", 64) + `"`
	call("zfs/transfer", destroy+`}`, 400, "confirmation_required")
	call("zfs/transfer", destroy+`,"password":"synthetic-secret","confirmName":"demo "}`, 400, "confirmation_required")
	call("zfs/transfer", destroy+`,"password":"wrong-password","confirmName":"demo"}`, 401, "invalid_credentials")
	call("zfs/transfer", destroy+`,"password":"synthetic-secret","confirmName":"demo"}`, 200, "unavailable")
	call("zfs/replace", `{"change":{"pool":"tank","target":"/dev/sda"}}`, 400, "invalid_request")
	call("zfs/replace", `{"change":{"pool":"tank"},"status":true}`, 200, "none")
	call("zfs/properties", `{"action":"edit","name":"tank/docs","values":{"mountpoint":"/etc"}}`, 400, "invalid_request")
	call("zfs/properties", `{"action":"edit","name":"tank/docs","values":{"sync":"disabled"},"confirmed":true}`, 400, "invalid_request")
	call("zfs/datasets", "", 200, "/srv/demo")
	call("zfs/snapshots/restore", `{"action":"rollback","source":"tank/data@s"}`, 200, "unavailable")
	call("zfs/snapshots/restore", `{"action":"delete","source":"tank/data@s"}`, 200, "unavailable")
	call("zfs/snapshots/create", `{"dataset":"tank","name":"manual","recursive":true}`, 200, "unavailable")
	call("zfs/snapshots/create", `{"dataset":"tank","name":"manual","confirmed":true}`, 400, "invalid_request")
	call("zfs/snapshots/create", `{"dataset":"tank","name":"bad@name"}`, 400, "invalid_request")
	call("zfs/snapshots/create", `{"dataset":"tank","name":"manual","password":"secret"}`, 400, "invalid_request")
	call("zfs/delete", `{"name":"tank"}`, 400, "invalid_request")
	call("zfs/delete", `{"name":"tank/a","review":{"tank/a":"1"}}`, 400, "invalid_request")
	call("zfs/delete", `{"review":"forged"}`, 400, "invalid_request")
	call("zfs/delete", `{"name":"tank/a","owner":"other"}`, 400, "invalid_request")
	call("zfs/delete", `{"name":"tank/a","command":"destroy"}`, 400, "invalid_request")
	call("zfs/delete", `{"name":"tank/a"}`, 200, "unavailable")
	deletion := `{"name":"tank/a","confirmed":true,"version":"` + strings.Repeat("a", 64) + `","confirmName":"tank/a","password":"synthetic-secret"}`
	call("zfs/delete", strings.Replace(deletion, "tank/a", "tank/b", 1), 400, "invalid_request")
	call("zfs/delete", strings.Replace(deletion, "synthetic-secret", "wrong-secret", 1), 401, "invalid_credentials")
	call("zfs/delete", deletion, 200, "unavailable")
	call("monitor", "", 200, "network")
	const changeSampling = `{"previous":{"retentionDays":365,"historyDisabled":false,"activeSeconds":5,"idleSeconds":60},"policy":{"retentionDays":30,"historyDisabled":true,"activeSeconds":10,"idleSeconds":120}}`
	call("monitor", changeSampling, 200, "ok")
	call("monitor", changeSampling, 409, "settings_conflict")
	call("monitor", `{"previous":{"retentionDays":30,"historyDisabled":true,"activeSeconds":10,"idleSeconds":120},"policy":{"retentionDays":365,"historyDisabled":false,"activeSeconds":0,"idleSeconds":60}}`, 400, "invalid_request")
	restored := monitor.New("mock")
	if err := auth.New(db, c).LoadSampling(ctx, restored); err != nil {
		t.Fatal(err)
	}
	if v, err := restored.Read(ctx); err != nil || v.Policy.Active != 10 || v.Policy.Idle != 120 || v.Policy.Days != 30 || !v.Policy.Disabled {
		t.Fatal(v.Policy, err)
	}
	call("packages", "", 200, "unknown")
	call("packages", `{"action":"selected","names":["--help"]}`, 400, "invalid_request")
	call("packages", `{"action":"install"}`, 400, "invalid_request")
	call("packages", `{"action":"install","names":["samba"]}`, 400, "invalid_request")
	call("packages", `{"action":"install","names":["smb","samba"]}`, 400, "invalid_request")
	call("packages", `{"action":"install","names":["smb","nfs","smart","smb"]}`, 200, "running")
	for deadline := time.Now().Add(3 * time.Second); ; {
		out := call("packages", "", 200, `"action":"install"`)
		if strings.Contains(out, `"status":"failed"`) && strings.Contains(out, `"installReason":"check"`) {
			break
		}
		if !strings.Contains(out, `"status":"running"`) || time.Now().After(deadline) {
			t.Fatal("missing install refusal")
		}
		time.Sleep(time.Millisecond * 10)
	}
	call("packages/upgrade", `{}`, 400, "confirmation_required")
	call("environment", "", 200, `"helper":true`)
	var settings struct{ Data config.Settings }
	if json.Unmarshal([]byte(call("settings", "", 200, `"history":[]`)), &settings) != nil || !settings.Data.Writable {
		t.Fatal("settings")
	}
	change := `{"policy":{"idleSeconds":60,"lifetimeSeconds":600,"failureLimit":5,"historyLimit":20},"confirmed":true,"revision":"` + settings.Data.Revision + `"}`
	call("settings", change, 200, "ok")
	call("settings", change, 409, "settings_conflict")
	call("settings", `{"listen":"127.0.0.1:8000"}`, 400, "invalid_request")
	call("settings", "", 200, `"idleSeconds":60`)
	var submitted struct{ Data struct{ ID string } }
	if err = json.Unmarshal([]byte(call("environment", "{}", 202, `"id":`)), &submitted); err != nil || submitted.Data.ID == "" {
		t.Fatal(err)
	}
	for i := 0; !strings.Contains(call("operations", "", 200, "progress"), `"done"`); i++ {
		if i > 100 {
			t.Fatal("scan")
		}
		time.Sleep(time.Millisecond * 10)
	}
	call("operations/"+submitted.Data.ID+"/cancel", "{}", 409, "cannot_cancel")
	call("operations/unknown/cancel", "{}", 404, "not_found")
	const create = `{"action":"create","username":"guest","role":"reader","newPassword":"reader-secret"}`
	call("accounts", create, 200, "ok")
	call("accounts", create, 409, "account_conflict")
	call("accounts", `{"action":"disable","id":1,"username":"owner","role":"admin"}`, 400, "confirmation_required")
	call("accounts", `{"action":"disable","id":1,"username":"owner","role":"admin","confirmed":true}`, 409, "last_admin")
	call("accounts", `{"action":"create","username":"other","role":"admin","newPassword":"reader-secret","confirmed":true}`, 400, "confirmation_required")
	call("accounts", `{"action":"create","username":"other","role":"admin","newPassword":"reader-secret","confirmed":true,"confirmUsername":"other","password":"reader-secret"}`, 401, "invalid_credentials")
	call("accounts", "", 200, "guest")
	login("guest", "reader-secret")
	call("packages", "", 403, "forbidden")
	call("packages", `{"action":"refresh"}`, 403, "forbidden")
	call("packages", `{"action":"install","names":["smb","nfs","smart","smb"]}`, 403, "forbidden")
	call("power", `{"action":"scheduleReboot","at":123}`, 403, "forbidden")
	call("power", `{"action":"cancelPlan"}`, 403, "forbidden")
	call("power", changePower, 403, "forbidden")
	call("power", `{"action":"status"}`, 403, "forbidden")
	if powerCalls != 1 {
		t.Fatal("reader reached helper")
	}
	call("packages/upgrade", `{}`, 403, "forbidden")
	call(fmt.Sprintf("monitor/history?from=%d&to=%d", at-1, at), "", 200, `"step":5000`)
	call("monitor/history?from=0&to=1000", "", 200, "[]")
	call("monitor/history?from=0&to=31536000001", "", 400, "invalid_request")
	call("monitor/history?from=1&to=0", "", 400, "invalid_request")
	call("monitor", "", 200, "disks")
	call("dashboard/sensors", "", 200, `"data":[`)
	call("dashboard/sensors?wake=true", "", 400, "invalid_request")
	call("network", "", 200, "eth0")
	call("network/listeners", "", 403, "forbidden")
	call("monitor", `{"previous":{"retentionDays":30,"historyDisabled":true,"activeSeconds":10,"idleSeconds":120},"policy":{"retentionDays":365,"historyDisabled":false,"activeSeconds":5,"idleSeconds":60}}`, 403, "forbidden")
	call("monitor", "", 200, `"activeSeconds":10`)
	call("environment", "", 200, "smartmontools")
	for _, key := range []string{"helper", "dependency", "installed", "checks", "version", "/usr/"} {
		if strings.Contains(call("environment", "", 200, "resources"), key) {
			t.Fatal(key)
		}
	}
	call("environment", "{}", 403, "forbidden")
	call("operations", "", 403, "forbidden")
	call("operations/unknown/cancel", "{}", 403, "forbidden")
	call("events?topic=operations&topic=environment", "", 403, "forbidden")
	call("accounts", "", 403, "forbidden")
	call("accounts", create, 403, "forbidden")
	call("audit", "", 403, "forbidden")
	if err := s.Notify(ctx, "admin", "restricted"); err != nil {
		t.Fatal(err)
	}
	if err := s.Notify(ctx, "all", "public"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(call("notifications", "", 200, `"unread":1`), "restricted") {
		t.Fatal("restricted content")
	}
	call("notifications", `{"id":1}`, 404, "not_found")
	call("notifications", `{"id":2,"accountId":1}`, 400, "invalid_request")
	call("notifications", `{"id":2}`, 200, "ok")
	call("notifications", "", 200, `"unread":0`)
	call("deliveries", "", 403, "forbidden")
	call("alerts", "", 403, "forbidden")
	call("alerts", "{}", 403, "forbidden")
	call("channels", "", 403, "forbidden")
	call("channels", `{"action":"test","id":1,"confirmed":true}`, 403, "forbidden")
	call("settings", "", 403, "forbidden")
	call("dashboard/stopped", "", 403, "forbidden")
	call("settings/export", "", 403, "forbidden")
	call("settings", `{}`, 403, "forbidden")
	call("settings/confirm", `{"id":"trial"}`, 403, "forbidden")
	call("session", "", 200, "reader")
	call("password", `{"password":"reader-secret","newPassword":"replacement"}`, 200, "ok")
	call("notifications", "", 401, "unauthorized")
	call("deliveries", "", 401, "unauthorized")
	call("alerts", "", 401, "unauthorized")
	call("channels", "", 401, "unauthorized")
	call("monitor/history?from=0&to=1000", "", 401, "unauthorized")
	call("monitor", "", 401, "unauthorized")
	call("navigation", "", 401, "unauthorized")
	call("session", "", 401, "unauthorized")
	login("guest", "replacement")
	if err = s.Logout(ctx, token); err != nil {
		t.Fatal(err)
	}
	login("owner", "synthetic-secret")
	call("notifications", "", 200, `"unread":2`)
	var policy struct{ Data auth.AlertPolicy }
	if err := json.Unmarshal([]byte(call("alerts", "", 200, "service")), &policy); err != nil {
		t.Fatal(err)
	}
	policy.Data.Services["demo.service"] = "watch"
	policyBody, _ := json.Marshal(policy.Data)
	call("alerts", string(policyBody), 200, "ok")
	call("alerts", string(policyBody), 409, "settings_conflict")
	call("alerts", "", 200, "demo.service")
	call("audit", "", 200, "alert_change")
	call("deliveries", "", 200, "inbox")
	call("channels", `{"action":"create","kind":"webhook","endpoint":"https://127.0.0.1/"}`, 400, "invalid_request")
	created := call("channels", `{"action":"create","kind":"webhook","endpoint":"https://example.invalid/private","secret":"private-token"}`, 200, `"id":1`)
	if err := os.WriteFile(filepath.Join(dir, "https.pem"), []byte("-----BEGIN EC PRIVATE KEY-----\nsynthetic-key\n-----END EC PRIVATE KEY-----"), 0600); err != nil {
		t.Fatal(err)
	}
	// 比较整个响应，避免新增字段绕过秘密字符串检查。
	const expectedExport = `{"data":{"version":1,"policy":{"idleSeconds":60,"lifetimeSeconds":600,"failureLimit":5,"historyLimit":20},"sampling":{"retentionDays":30,"historyDisabled":true,"activeSeconds":10,"idleSeconds":120}}}`
	var gotExport, wantExport any
	call("dashboard/stopped", "", 200, `"data":[]`)
	payload := call("settings/export", "", 200, "sampling")
	if json.Unmarshal([]byte(payload), &gotExport) != nil || json.Unmarshal([]byte(expectedExport), &wantExport) != nil || !reflect.DeepEqual(gotExport, wantExport) {
		t.Fatal("unexpected export fields or values")
	}

	call("channels", `{"action":"test","id":1}`, 400, "confirmation_required")
	call("channels", `{"action":"enable","id":1,"confirmed":true}`, 200, "success")
	if strings.Contains(created+call("channels", "", 200, `"enabled":true`)+call("audit", "", 200, "channel_enable"), "private") {
		t.Fatal("channel data exposed")
	}
	audit := call("audit", "", 200, "createdAt")
	for _, want := range []string{`"actor":"guest","action":"submit_scan","target":"environment","result":"denied"`, `"actor":"owner","action":"rescan","target":"environment","result":"success"`, `"actor":"guest","action":"audit","target":"-","result":"denied"`, `"actor":"owner","action":"create_reader","target":"guest","result":"failed"`, `"action":"create_reader","target":"guest","result":"success"`} {
		if !strings.Contains(audit, want) {
			t.Fatal(want)
		}
	}
	call("audit?before=1", "", 200, `"data":[]`)
	call("audit?before=-1", "", 400, "invalid_request")
	testNavigation(t, call, login)
	login("owner", "synthetic-secret")
	call("protection", `{"dataset":"tank","hours":[1,null,3],"revision":0,"excluded":false,"identity":"`+strings.Repeat("a", 64)+`"}`, 400, "invalid_request")
	ownerToken, ownerCSRF := token, csrf
	login("guest", "replacement")
	guestToken, guestCSRF := token, csrf
	call("directories", fileWrite, 403, "forbidden")
	for _, proto := range []string{"smb", "nfs"} {
		list := `{"action":"` + proto + `History"}`
		preview := `{"action":"` + proto + `Restore","version":"314159"`
		confirm := preview + `,"confirmed":true,"ticket":"` + strings.Repeat("6c", 32) + `","confirmTarget":"314159"`
		call("shares", list, 403, "forbidden")
		call("shares", preview+"}", 403, "forbidden")
		call("shares", confirm+`,"password":"reader-secret"}`, 403, "forbidden")
	}
	const history = "tasks/history?timer=test.timer"
	const logs = "tasks/logs?timer=test.timer&id=11111111111111111111111111111111"
	revoke := false
	evidence := tasks.Evidence{Service: "test.service"}
	s.TaskArchive.Read = func(ctx context.Context, timer, id string) (tasks.Evidence, error) {
		if revoke {
			if err := s.Logout(ctx, token); err != nil {
				t.Fatal(err)
			}
		}
		return evidence, nil
	}
	call("tasks/failures", "", 200, `"data":[]`)
	call("tasks/failures?wake=true", "", 400, "invalid_request")
	call(history, "", 200, `"items":[],"partial":false`)
	evidence.Partial = true
	call(history, "", 503, "unavailable")
	evidence.Runs = []tasks.Run{{ID: strings.Repeat("1", 32), Start: time.Now().UnixMilli(), Result: "unknown"}}
	evidence.Lines = []tasks.Line{{At: 1, Text: "progress"}}
	if out := call("disks", "", 200, "Demo"); strings.Contains(out, "fingerprint") || strings.Contains(out, "identity") {
		t.Fatal("disk identity leaked")
	}
	call("events?topic=disks", "", 400, "invalid_request")
	if strings.Contains(call("zfs/datasets", "", 200, "demo/data/vol"), "mountpoint") {
		t.Fatal("reader saw mountpoint")
	}
	call("protection", `{"dataset":"tank","hours":[1,2,3],"revision":0,"excluded":true,"identity":"synthetic"}`, 403, "forbidden")
	call("protection", `{"allowWake":true}`, 400, "invalid_request")
	call("protection?allowWake=true", "", 400, "invalid_request")
	call("protection", "", 503, "unavailable")
	call("zfs/snapshots", "", 200, "demo/data@sample")
	call("zfs/snapshots?allowWake=true", "", 400, "invalid_request")
	call("zfs/snapshots/restore", `{"action":"rollback","source":"tank/data@s"}`, 403, "forbidden")
	call("zfs/snapshots/restore", `{"action":"delete","source":"tank/data@s"}`, 403, "forbidden")
	call("zfs/snapshots/create", `{"dataset":"tank","name":"manual"}`, 403, "forbidden")
	call("zfs/snapshots", `{"pool":"demo","ticket":"fake","allowWake":true}`, 403, "forbidden")
	call("zfs/snapshots", `{"action":"create"}`, 400, "invalid_request")
	call("zfs/datasets?admin=true", "", 400, "invalid_request")
	call("zfs/datasets", "{}", 405, "method_not_allowed")
	call("zfs/pools", "", 200, "demo")
	call("zfs/monitor", "", 403, "forbidden")
	call("events?topic=zfsMonitor", "", 400, "invalid_request")
	call("events?topic=zfs", "", 400, "invalid_request")
	call("events?topic=datasets", "", 400, "invalid_request")
	call("zfs/pools?admin=true", "", 400, "invalid_request")
	call("zfs/pools", "{}", 405, "method_not_allowed")
	call("disks?admin=true", "", 400, "invalid_request")
	call("disks/check", checkDisk, 403, "forbidden")
	call("disks/check", `{"test":"long",`+checkDisk[1:], 403, "forbidden")
	call("disks", "{}", 405, "method_not_allowed")
	call("disks/initialize", `{"change":{"name":"sda"}}`, 403, "forbidden")
	call("zfs/encryption", `{"change":{"mode":"status","name":"tank/data","allowWake":true}}`, 403, "forbidden")
	call("zfs/transfer", `{"mode":"scan"}`, 403, "forbidden")
	call("zfs/transfer", destroy+`,"password":"synthetic-secret","confirmName":"demo"}`, 403, "forbidden")
	call("zfs/replace", `{"change":{"pool":"tank","confirmed":true}}`, 403, "forbidden")
	call("zfs/replace", `{"change":{"pool":"tank"},"status":true}`, 403, "forbidden")
	call("zfs/properties", `{"action":"create","name":"tank/docs","values":{}}`, 403, "forbidden")
	call("zfs/properties", `{"action":"edit","name":"tank/docs","values":{"sync":"disabled"},"confirmed":true,"version":"`+strings.Repeat("1", 64)+`"}`, 403, "forbidden")
	call("zfs/volumes", `{"action":"create","name":"tank/v","mib":1}`, 403, "forbidden")
	call("zfs/volumes", `{"action":"grow","name":"tank/v","mib":1,"confirmed":true,"ticket":"`+strings.Repeat("a", 64)+`"}`, 403, "forbidden")
	call("zfs/delete", deletion, 403, "forbidden")
	if strings.Contains(call("processes", `{"action":"summary"}`, 200, "1024"), "privateProcess") {
		t.Fatal("process identity leaked")
	}
	call("processes", `{"action":"list"}`, 403, "forbidden")
	call("processes", force+"}", 403, "forbidden")
	call("services", `{"action":"list"}`, 200, `"code":"ok"`)
	call("services", `{"action":"detail","name":"ssh.service"}`, 403, "forbidden")
	call("services", serviceChange+"}", 403, "forbidden")
	call("identities", `{"action":"list"}`, 503, "unavailable")
	call("identities", `{"action":"resetPassword","linuxPassword":"synthetic-private","name":"alex","id":1001}`, 403, "forbidden")
	call("directories", `{"action":"roots","path":""}`, 403, "forbidden")
	call("directories", directory, 403, "forbidden")
	call("directories", directoryConfirmed, 403, "forbidden")
	call("directories", `{"action":"inspect","path":"/srv/data"}`, 403, "forbidden")
	call("identities", samba+`,"confirmTarget":"alex","password":"reader-secret"}`, 403, "forbidden")
	call("identities", identity+`,"confirmTarget":"family","password":"synthetic-private"}`, 403, "forbidden")
	call("identities", `{"action":"user","name":"guest","primary":"family"}`, 403, "forbidden")
	call("remotes", transfer+"}", 403, "forbidden")

	call("shares", managedSMB+`,"password":"reader-secret"}`, 403, "forbidden")
	call("shares", `{"action":"preview"}`, 403, "forbidden")
	call("shares", export+`,"password":"synthetic-secret"}`, 403, "forbidden")
	call("remotes", `{"action":"list"}`, 403, "forbidden")
	call("remotes", `{"action":"create","name":"demo","provider":"sftp","user":"guest","endpoint":"example.invalid:22","secret":"synthetic-private"}`, 403, "forbidden")
	call("mounts", `{"action":"list"}`, 403, "forbidden")
	call("mounts", `{"action":"unmount","device":"sdb","path":"/mnt/data","confirmed":true,"version":"`+strings.Repeat("1", 64)+`"}`, 403, "forbidden")
	call("tasks", "", 200, "upcoming")
	call("tasks?schedules=true", "", 403, "forbidden")
	if strings.Contains(call(history, "", 200, "unknown"), "progress") {
		t.Fatal("log leaked")
	}
	evidence.Runs = nil
	call(history, "", 200, `"partial":true`)
	evidence.Partial = false
	call(logs, "", 403, "forbidden")
	call(history+"&timer=x.timer", "", 400, "invalid_request")
	call("tasks", "{}", 405, "method_not_allowed")
	for _, action := range []string{"open", "preview", "compare", "save", "previewImport", "import", "inspect", "enable", "disable", "run", "stop", "delete", "inspectScrub", "previewScrub", "startScrub", "scheduleScrub", "openSchedule", "previewSchedule", "saveSchedule"} {
		call("tasks/editor", `{"action":"`+action+`","confirmed":true,"draft":{"name":"qishu-demo.timer","script":"synthetic-private"}}`, 403, "forbidden")
	}
	call("monitor", "", 200, "points")
	token, csrf = ownerToken, ownerCSRF
	call("tasks?schedules=true", "", 200, "upcoming")
	call("tasks/editor", `{"action":"saveSchedule","draft":{"name":"qishu-snap_test.timer"},"version":"stale","confirmed":true}`, 400, "confirmation_required")
	for _, action := range []string{"inspectScrub", "previewScrub", "startScrub", "scheduleScrub"} {
		call("tasks/editor", `{"action":"`+action+`","pool":"tank"}`, 400, "confirmation_required")
	}
	call("tasks/editor", `{"action":"scheduleScrub","pool":"tank","allowWake":true,"confirmed":true}`, 400, "confirmation_required")
	call("tasks/editor", `{"action":"startScrub","pool":"tank","allowWake":true,"confirmed":false}`, 400, "invalid_request")
	call("audit", "", 200, `"actor":"guest","action":"dataset_edit","target":"tank/docs","result":"denied"`)
	call("tasks/editor", `{"action":"save","confirmed":true,"draft":{"name":"qishu-demo.timer","user":"root"}}`, 400, "confirmation_required")
	call("tasks/editor", `{"action":"save","authorizedTarget":"qishu-demo.timer"}`, 400, "invalid_request")
	for _, action := range []string{"enable", "run", "import"} {
		call("tasks/editor", `{"action":"`+action+`","confirmed":true,"draft":{"name":"qishu-demo.timer"},"confirmName":"qishu-other.timer","password":"synthetic-secret"}`, 400, "confirmation_required")
		call("tasks/editor", `{"action":"`+action+`","confirmed":true,"draft":{"name":"qishu-demo.timer"},"confirmName":"qishu-demo.timer","password":"incorrect"}`, 401, "invalid_credentials")
	}
	call("tasks/editor", `{"action":"open"}`, 503, "editor_unavailable")
	if strings.Contains(call("audit", "", 200, "taskEditor"), "synthetic-private") {
		t.Fatal("task content in audit")
	}
	proof := "1780000000/90001/" + strings.Repeat("b", 64)
	queries := schema.New(db)
	if err := queries.RecordAudit(ctx, schema.RecordAuditParams{Actor: "owner", Action: "replacementEvidence", Target: "tank operation", Result: proof, CreatedAt: time.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	public := call("audit", "", 200, `"action":"replacementEvidence","target":"tank operation","result":"recorded"`)
	if strings.Contains(public, proof) || strings.Contains(public, strings.Repeat("b", 64)) {
		t.Fatal("replacement proof exposed")
	}
	if stored, err := queries.ReplacementEvidence(ctx, "tank operation"); err != nil || stored != proof {
		t.Fatal("replacement proof lost", err)
	}
	accounts, err := s.Accounts(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	var guestID int64
	for _, account := range accounts {
		if account.Username == "guest" {
			guestID = account.ID
		}
	}
	body, err := json.Marshal(auth.Mutation{Action: "switch", ID: guestID, Username: "guest", Role: "reader", Confirmed: true, ConfirmUsername: "guest", Password: "synthetic-secret"})
	if err != nil {
		t.Fatal(err)
	}
	call("accounts", string(body), 200, "ok")
	token, csrf = guestToken, guestCSRF
	call("processes", `{"action":"list"}`, 401, "unauthorized")
	call("services", `{"action":"list"}`, 401, "unauthorized")
	call("packages", "", 401, "unauthorized")
	call("packages", `{"action":"all"}`, 401, "unauthorized")
	call("packages", `{"action":"install","names":["smb","nfs","smart","smb"]}`, 401, "unauthorized")
	call("packages/upgrade", `{}`, 401, "unauthorized")
	call("identities", `{"action":"list"}`, 401, "unauthorized")
	call("shares", `{"action":"preview"}`, 401, "unauthorized")
	call("remotes", `{"action":"list"}`, 401, "unauthorized")
	call("disks", "", 401, "unauthorized")
	call("zfs/snapshots/restore", `{"action":"rollback","source":"tank/data@s"}`, 401, "unauthorized")
	call("zfs/snapshots/restore", `{"action":"delete","source":"tank/data@s"}`, 401, "unauthorized")
	call("zfs/snapshots/create", `{"dataset":"tank","name":"manual"}`, 401, "unauthorized")
	call("protection", "", 401, "unauthorized")
	call("protection", `{}`, 401, "unauthorized")
	call("zfs/snapshots", "", 401, "unauthorized")
	call("zfs/datasets", "", 401, "unauthorized")
	call("zfs/pools", "", 401, "unauthorized")
	call("tasks", "", 401, "unauthorized")
	call(logs, "", 401, "unauthorized")
	call("monitor/history?from=0&to=1000", "", 401, "unauthorized")
	call("monitor", "", 401, "unauthorized")
	call("navigation", "", 401, "unauthorized")
	login("owner", "synthetic-secret")
	call(logs, "", 200, "progress")
	call(strings.Replace(logs, "test.timer", "other.timer", 1), "", 404, "not_found")
	revoke = true
	if strings.Contains(call(logs, "", 401, "unauthorized"), "progress") {
		t.Fatal("revoked while reading logs")
	}
	revoke = false
	login("owner", "synthetic-secret")
	readDatasets = func(ctx context.Context, admin bool) (zfs.Datasets, error) {
		if err := s.Logout(ctx, token); err != nil {
			t.Fatal(err)
		}
		return zfs.NewDatasets("mock", nil)(ctx, admin)
	}
	if strings.Contains(call("zfs/datasets", "", 401, "unauthorized"), "demo") {
		t.Fatal("revoked during dataset read")
	}
	login("owner", "synthetic-secret")
	s.ProcessOperation = func(ctx context.Context, f processes.Frame) processes.Result {
		if err := s.Logout(ctx, token); err != nil {
			t.Fatal(err)
		}
		return processes.Result{Code: "ok", Rows: []processes.Row{{Detail: &processes.Detail{Name: "privateProcess"}}}}
	}
	if strings.Contains(call("processes", `{"action":"list"}`, 401, "unauthorized"), "privateProcess") {
		t.Fatal("process disclosure")
	}
	login("owner", "synthetic-secret")
	revokeNetwork = true
	if strings.Contains(call("network/listeners", "", 401, "unauthorized"), "privateProcess") {
		t.Fatal("listener disclosure")
	}
	login("owner", "synthetic-secret")
	readMonitor = func(ctx context.Context) zfs.Monitoring {
		if err := s.Logout(ctx, token); err != nil {
			t.Fatal(err)
		}
		return zfs.Monitoring{ARC: zfs.ARC{State: "private"}}
	}
	if strings.Contains(call("zfs/monitor", "", 401, "unauthorized"), "private") {
		t.Fatal("revoked during monitor read")
	}
	login("owner", "synthetic-secret")
	readPools = func(ctx context.Context) (zfs.Inventory, error) {
		return zfs.Inventory{}, fmt.Errorf("private failure")
	}
	if strings.Contains(call("zfs/pools", "", 503, "unavailable"), "private") {
		t.Fatal("raw error exposed")
	}
	readPools = func(ctx context.Context) (zfs.Inventory, error) {
		if err := s.Logout(ctx, token); err != nil {
			t.Fatal(err)
		}
		return zfs.New("mock")(ctx)
	}
	if strings.Contains(call("zfs/pools", "", 401, "unauthorized"), "demo") {
		t.Fatal("revoked during pool read")
	}
	login("owner", "synthetic-secret")
	readDisks = func(ctx context.Context, admin bool) (disks.Inventory, error) {
		if err := s.Logout(ctx, token); err != nil {
			t.Fatal(err)
		}
		return disks.New("mock")(ctx, admin)
	}
	if strings.Contains(call("disks", "", 401, "unauthorized"), "fingerprint") {
		t.Fatal("revoked during disk read")
	}
	login("owner", "synthetic-secret")
	readTimers = func(context.Context) (tasks.Inventory, error) {
		return tasks.Inventory{}, fmt.Errorf("synthetic failure")
	}
	call("tasks", "", 503, "unavailable")
	readTimers = func(ctx context.Context) (tasks.Inventory, error) {
		if err := s.Logout(ctx, token); err != nil {
			t.Fatal(err)
		}
		return tasks.New("mock")(ctx)
	}
	if strings.Contains(call("tasks", "", 401, "unauthorized"), "demo.timer") {
		t.Fatal("revoked during inventory")
	}
}

func testNavigation(t *testing.T, call func(string, string, int, string) string, login func(string, string)) {
	const path = "navigation"
	const create = `{"action":"create","link":{"name":"First","group":"Home","position":3,"icon":"grid","internal":"https://app.invalid/"}}`
	for _, url := range []string{"javascript:alert(1)", "//app.invalid", "https://user:pass@app.invalid", "file:///etc", "http://:80", "http://app.invalid:65536", "https://app.invalid\\evil"} {
		call(path, strings.Replace(create, "https://app.invalid/", url, 1), 400, "invalid_request")
	}
	call(path, create, 200, "ok")
	var snapshot struct{ Data auth.Navigation }
	read := func() auth.Navigation {
		if err := json.Unmarshal([]byte(call(path, "", 200, "links")), &snapshot); err != nil {
			t.Fatal(err)
		}
		return snapshot.Data
	}
	id := read().Links[0].ID
	call(path, strings.Replace(strings.Replace(create, "First", "Second", 1), "3", "1", 1), 200, "ok")
	if read().Links[0].Link.Name != "Second" {
		t.Fatal("order")
	}
	update := `{"action":"update","id":"` + id + `","link":{"name":"Updated","group":"Apps","description":"demo","icon":"folder","external":"https://external.invalid"}}`
	call(path, update, 200, "ok")
	remove := `{"action":"delete","id":"` + id + `","confirmed":true}`
	favorite := `{"action":"favorite","id":"` + id + `"}`
	login("guest", "replacement")
	for _, body := range []string{create, update, remove} {
		call(path, body, 403, "forbidden")
	}
	if x := read().Links[0]; x.ID != id || x.Link.Name != "Updated" || x.Link.Description != "demo" {
		t.Fatal("public update")
	}
	const layout = `{"username":"guest","items":[{"id":"favorites","width":"full","visibility":"hidden"},{"id":"monitor","width":"half","visibility":"shown"},{"id":"tasks","width":"half","visibility":"shown"}]}`
	extended := strings.TrimSuffix(layout, "]}")
	for _, id := range []string{"network", "disks", "pools", "arc", "protection", "failures", "operations", "services", "inbox", "pages"} {
		extended += `,{"id":"` + id + `","width":"half","visibility":"shown"}`
	}
	extended += "]}"
	call("dashboard", extended, 200, "ok")
	call("dashboard", "", 200, extended)
	call("dashboard", strings.Replace(extended, "pages", "arc", 1), 400, "invalid_request")
	call("dashboard", layout, 200, "ok")
	for _, bad := range []string{strings.Replace(layout, "tasks", "monitor", 1), strings.Replace(layout, "tasks", "other", 1), strings.Replace(layout, "full", "large", 1), strings.Replace(layout, "hidden", "none", 1), `{"username":"guest"}`, `{"username":"guest","items":null}`} {
		call("dashboard", bad, 400, "invalid_request")
	}
	call(path, favorite, 200, "ok")
	call(path, `{"action":"mode","mode":"external"}`, 200, "ok")
	call(path, `{"action":"mode","mode":"auto"}`, 400, "invalid_request")
	login("owner", "synthetic-secret")
	call("dashboard", layout, 403, "forbidden")
	call("dashboard", "", 200, `"items":[]`)
	if x := read(); x.Mode != "internal" || x.Links[0].Favorite {
		t.Fatal("isolation")
	}
	call(path, favorite, 200, "ok")
	login("guest", "replacement")
	call("dashboard", "", 200, layout)
	call("dashboard", `{"username":"guest","items":[]}`, 200, "ok")
	call("dashboard", "", 200, `"items":[]`)
	if x := read(); x.Mode != "external" || !x.Links[0].Favorite {
		t.Fatal("persistence")
	}
	call(path, strings.Replace(favorite, "favorite", "unfavorite", 1), 200, "ok")
	if read().Links[0].Favorite {
		t.Fatal("unfavorite")
	}
	call(path, favorite, 200, "ok")
	login("owner", "synthetic-secret")
	if !read().Links[0].Favorite {
		t.Fatal("owner favorite")
	}
	call(path, strings.Replace(remove, "true", "false", 1), 400, "confirmation_required")
	call(path, remove, 200, "ok")
	login("guest", "replacement")
	if x := read(); len(x.Links) != 1 || x.Links[0].Favorite {
		t.Fatal("deleted favorite")
	}
	call(path, favorite, 404, "not_found")
}

func TestEditorEmptyArrays(t *testing.T) {
	w := httptest.NewRecorder()
	respondEditor(w, tasks.Result{Code: "ok"})
	var body struct{ Data tasks.Result }
	if json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Data.Users == nil || body.Data.Times == nil {
		t.Fatal(w.Body.String())
	}
}

func TestObservationGate(t *testing.T) {
	h := observation(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"GET", "environment", 204}, {"POST", "environment", 403}, {"POST", "packages", 403}, {"GET", "disks", 204}, {"POST", "session", 204}, {"DELETE", "session", 204},
		{"POST", "power", 403}, {"POST", "zfs/create", 403}, {"POST", "settings", 403},
		{"POST", "operations/id/cancel", 403}, {"POST", "transfer", 403}, {"PUT", "future", 403},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, "/api/"+tc.path, nil))
		if w.Code != tc.status {
			t.Errorf("%s %s: %d", tc.method, tc.path, w.Code)
		}
	}
}

// 部署探针仅访问健康路径，须区分普通模式和观察模式。
func TestObservationHealthProbe(t *testing.T) {
	for _, observing := range []bool{false, true} {
		s := &auth.Service{ObservationOnly: observing}
		h := New(nil, s, nil, nil, nil, nil, nil, nil, nil, network.Reader{})
		options := http.StatusMethodNotAllowed
		if observing {
			options = http.StatusForbidden
		}
		for method, want := range map[string]int{"GET": http.StatusOK, "OPTIONS": options} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(method, "/api/health", nil))
			if w.Code != want {
				t.Fatalf("observation=%v %s: %d", observing, method, w.Code)
			}
		}
	}
}
