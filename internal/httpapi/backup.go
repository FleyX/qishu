package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/backup"
	"strconv"
	"strings"
	"time"
)

func backupRequest(w http.ResponseWriter, r *http.Request, s *auth.Service, token, source string) {
	var in auth.BackupRequest
	if r.URL.RawQuery != "" || !credentials(r, &in) {
		authError(w, auth.Invalid)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
	defer cancel()
	started := false
	err := s.Backup(ctx, token, source, in, func(out backup.Result) error {
		var reader io.Reader
		var size int64
		ctl := http.NewResponseController(w)
		hash := sha256.New()
		if out.Download != nil {
			reader = io.TeeReader(out.Download, hash)
			size = out.Size
		} else {
			b, e := json.Marshal(map[string]any{"data": out})
			if e != nil {
				return e
			}
			reader = bytes.NewReader(b)
			size = int64(len(b))
		}
		buf := make([]byte, min(size, 256<<10))
		for remaining := size; remaining > 0; {
			n, e := io.ReadFull(reader, buf[:min(int64(len(buf)), remaining)])
			if e != nil {
				return e
			}
			remaining -= int64(n)
			if out.Download != nil && remaining == 0 && !strings.HasSuffix(in.File, fmt.Sprintf("-%x.age", hash.Sum(nil))) {
				return io.ErrUnexpectedEOF
			}
			if _, e = s.Observe(ctx, token, true); e != nil {
				return e
			}
			if e = ctl.SetWriteDeadline(time.Now().Add(10 * time.Second)); e != nil && out.Download != nil {
				return e
			}
			if !started {
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
				w.Header().Set("Content-Type", "application/json")
				if out.Download != nil {
					w.Header().Set("Content-Type", "application/octet-stream")
					w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", in.File))
				}
				started = true
			}
			if written, e := w.Write(buf[:n]); e != nil || written != n {
				return io.ErrShortWrite
			}
		}
		if out.Download != nil {
			return ctl.Flush()
		}
		return nil
	})
	if err != nil && !started {
		authError(w, err)
	}
}
