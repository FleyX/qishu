package httpapi

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/url"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/directories"
	"strconv"
	"time"
)

// 保留最后一字节，直到 Helper 与 Web 都完成复验。零长度文件也延迟发送响应头。
type downloadSink struct {
	w         http.ResponseWriter
	remaining int64
	last      byte
	started   bool
}

func (d *downloadSink) Write(p []byte) (int, error) {
	n := len(p)
	if int64(n) > d.remaining {
		return 0, http.ErrContentLength
	}
	d.remaining -= int64(n)
	if d.remaining == 0 && n > 0 {
		d.last = p[n-1]
		p = p[:n-1]
	}
	if len(p) > 0 {
		d.started = true
		if _, e := d.w.Write(p); e != nil {
			return 0, e
		}
	}
	return n, nil
}
func transferRequest(w http.ResponseWriter, r *http.Request, s *auth.Service, token string) {
	var q directories.Request
	h := r.Header.Values("X-Qishu-Transfer")
	raw, err := url.PathUnescape(r.Header.Get("X-Qishu-Transfer"))
	if len(h) != 1 || err != nil || len(raw) > 16384 || r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Content-Encoding") != "" || r.Header.Get("Content-Type") != "application/octet-stream" || json.Unmarshal([]byte(raw), &q, json.RejectUnknownMembers(true)) != nil || q.Action == "upload" && r.ContentLength != q.Size || q.Action == "download" && r.ContentLength != 0 {
		authError(w, auth.Invalid)
		return
	}
	sink := downloadSink{w: w, remaining: q.Size}
	out, err := s.Transfer(r.Context(), token, q, func(ctx context.Context, f directories.Frame, authorize directories.BeginPublish) directories.Result {
		ctl := http.NewResponseController(w)
		deadline := time.Now().Add(24 * time.Hour)
		ctl.SetReadDeadline(deadline)
		ctl.SetWriteDeadline(deadline)
		interrupted := make(chan struct{})
		stop := context.AfterFunc(ctx, func() { ctl.SetReadDeadline(time.Now()); ctl.SetWriteDeadline(time.Now()); close(interrupted) })
		defer func() {
			if !stop() {
				<-interrupted
			}
		}()
		if q.Action == "download" {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", strconv.FormatInt(q.Size, 10))
		}
		return s.FileTransfer(ctx, f, r.Body, &sink, authorize)
	})
	if q.Action == "download" {
		if err == nil && out.Code == "ok" && sink.remaining == 0 {
			if q.Size > 0 {
				w.Write([]byte{sink.last})
			} else {
				w.WriteHeader(200)
			}
			return
		}
		if sink.started {
			panic(http.ErrAbortHandler)
		}
		w.Header().Del("Content-Length")
	}
	if err != nil {
		authError(w, err)
		return
	}
	if out.Code == "unavailable" || q.Action == "download" {
		failure(w, 503, "unavailable")
		return
	}
	respond(w, 200, map[string]any{"data": out})
}
