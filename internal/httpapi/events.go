package httpapi

import (
	"io"
	"net/http"
	"time"

	"qishu/internal/modules/auth"
)

// 每条连接只保留两个版本号，慢读者跳过中间变化，重连始终触发全量补取。
func events(w http.ResponseWriter, r *http.Request, s *auth.Service, token string) {
	var operations, environment bool
	for _, topic := range r.URL.Query()["topic"] {
		switch topic {
		case "operations":
			operations = true
		case "environment":
			environment = true
		default:
			authError(w, auth.Invalid)
			return
		}
	}
	if !operations && !environment {
		authError(w, auth.Invalid)
		return
	}
	ctl := http.NewResponseController(w)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var lastOps, lastEnv uint64
	for i := 0; ; i++ {
		ops, env := s.Revisions()
		var frame string
		if operations && (i == 0 || ops != lastOps) {
			frame += "data: operations\n\n"
		}
		if environment && (i == 0 || env != lastEnv) {
			frame += "data: environment\n\n"
		}
		if frame == "" && i%15 == 0 {
			frame = ": keepalive\n\n"
		}
		if _, err := s.Observe(r.Context(), token, operations); err != nil {
			if i == 0 {
				s.Reject(r.Context(), token, err)
				authError(w, err)
			}
			return
		}
		if i == 0 {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("X-Accel-Buffering", "no")
		}
		if frame != "" {
			_ = ctl.SetWriteDeadline(time.Now().Add(3 * time.Second))
			if _, err := io.WriteString(w, frame); err != nil || ctl.Flush() != nil {
				return
			}
			_ = ctl.SetWriteDeadline(time.Time{})
		}
		lastOps, lastEnv = ops, env
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}
