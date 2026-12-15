package httpapi

import (
	"encoding/json/v2"
	"net/http"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/journal"
)

func journalQuery(w http.ResponseWriter, r *http.Request, s *auth.Service, token string) {
	var in *struct {
		journal.Filter
		Export bool `json:"export"`
	}

	if r.URL.RawQuery != "" || !credentials(r, &in) || in == nil {
		authError(w, auth.Invalid)
		return
	}
	started := false
	err := s.QueryJournal(r.Context(), token, in.Filter, in.Export, func(out journal.Result) error {
		b, err := json.Marshal(map[string]any{"data": out})
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json")
		for len(b) > 0 {
			if _, err = s.Observe(r.Context(), token, true); err != nil {
				return err
			}
			started = true
			n := min(len(b), 16384)
			if _, err = w.Write(b[:n]); err != nil {
				return err
			}
			b = b[n:]
		}
		return nil
	})
	// 撤权后截断 JSON，客户端仅在完整解析后才生成文件。
	if err == nil || started {
		return
	}
	switch err {
	case auth.JournalFailed:
		failure(w, 503, "journal_failed")
	case auth.JournalUnavailable:
		failure(w, 503, "journal_unavailable")
	default:
		authError(w, err)
	}
}
