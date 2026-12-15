package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"io/fs"
	"net/http"
	"path"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/disks"
	"qishu/internal/modules/environment"
	"qishu/internal/modules/monitor"
	"qishu/internal/modules/network"
	"qishu/internal/modules/tasks"
	"qishu/internal/modules/zfs"
	"strings"
)

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func failure(w http.ResponseWriter, status int, code string) {
	respond(w, status, map[string]any{"error": map[string]string{"code": code}})
}

func New(assets fs.FS, service *auth.Service, scanner *environment.Scanner, live *monitor.Sampler, inventory tasks.Reader, disksRead disks.Reader, poolsRead zfs.Reader, datasetsRead zfs.DatasetReader, monitorRead zfs.MonitorReader, netRead network.Reader) http.Handler {
	r := chi.NewRouter()
	authRoutes(r, service, scanner, live, inventory, disksRead, poolsRead, datasetsRead, monitorRead, netRead)
	r.Get("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		respond(w, http.StatusOK, map[string]any{"data": map[string]string{"status": "ok"}})
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) { failure(w, 405, "method_not_allowed") })
	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		p := path.Clean(req.URL.Path)
		if p == "/api" || strings.HasPrefix(p, "/api/") || assets == nil {
			failure(w, 404, "not_found")
			return
		}
		if req.Method != "GET" && req.Method != "HEAD" {
			failure(w, 405, "method_not_allowed")
			return
		}
		if path.Ext(p) == "" && !strings.HasPrefix(p, "/assets/") {
			req.URL.Path = "/"
		}
		http.FileServerFS(assets).ServeHTTP(w, req)
	})
	return r
}
