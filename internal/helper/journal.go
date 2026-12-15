package helper

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"qishu/internal/modules/journal"
	"time"
)

func Journal(ctx context.Context, f journal.Filter) (journal.Result, error) {
	var out journal.Result
	body, err := json.Marshal(f)
	if err != nil {
		return out, err
	}
	err = readEvidence(ctx, "journal "+string(body), &out)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
		return journal.Result{}, nil
	}
	return out, err
}

func parseJournal(body []byte) (journal.Filter, bool) {
	var f journal.Filter
	if len(body) == 0 || body[0] != '{' || json.Unmarshal(body, &f, json.RejectUnknownMembers(true)) != nil || !f.Valid() {
		return journal.Filter{}, false
	}
	return f, true
}

func serveJournal(w io.Writer, body []byte) {
	f, ok := parseJournal(body)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out, err := journal.Read(ctx, f)
	if err != nil {
		return
	}
	// nil 区分无可用日志和正常空结果。
	if out.Entries == nil {
		io.WriteString(w, `{"entries":null}`)
		return
	}
	json.MarshalWrite(w, out)
}
