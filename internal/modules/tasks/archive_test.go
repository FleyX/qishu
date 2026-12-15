package tasks

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"qishu/internal/database"
	"qishu/internal/database/schema"
)

func TestEvidenceBoundary(t *testing.T) {
	for _, timer := range []string{"x.service", "../x.timer", "a.timer\ntask b.timer", "*.timer", "a@.timer", strings.Repeat("a", 256) + ".timer"} {
		if Valid(timer, "") {
			t.Fatal(timer)
		}
	}
	for _, id := range []string{"--help", strings.Repeat("a", 31), strings.Repeat("z", 32)} {
		if Valid("a.timer", id) {
			t.Fatal(id)
		}
	}
	for _, line := range []string{"password=123", "token Bearer hidden", "progress\nsecret", "https://secret@host", "private-key", "arbitrary secret"} {
		if redact(line) != "[REDACTED]" {
			t.Fatal("unsafe output")
		}
	}
	if redact("progress 20%") != "progress 20%" {
		t.Fatal("progress lost")
	}
	r := Run{Result: "unknown"}
	r.event(map[string]any{"MESSAGE_ID": "39f53479d3a045ac8e11786248231fbf", "JOB_RESULT": "done"}, 10)
	if r.Result != "unknown" || r.End != 0 {
		t.Fatal("starting a service is not completion")
	}
	r.event(map[string]any{"MESSAGE_ID": "98e322203f7a4ed290d09fe03c09fe15", "COMMAND": "ExecStart", "EXIT_CODE": "exited", "EXIT_STATUS": "0"}, 11)
	if r.Exit == nil || *r.Exit != 0 || r.Result != "unknown" || r.End != 0 {
		t.Fatal("exit zero without terminal evidence", r)
	}
	r = Run{Result: "unknown"}
	r.event(map[string]any{"MESSAGE_ID": "98e322203f7a4ed290d09fe03c09fe15", "COMMAND": "ExecStart", "EXIT_CODE": "killed", "EXIT_STATUS": "15"}, 12)
	r.event(map[string]any{"MESSAGE_ID": "d9b373ed55a64feb8242e02dbe79a49c"}, 13)
	r.event(map[string]any{"MESSAGE_ID": "9d1aaa27d60140bd96365438aad20286", "JOB_TYPE": "stop", "JOB_RESULT": "done"}, 14)
	if r.Result != "stopped" || r.End != 14 || r.Exit != nil {
		t.Fatal(r)
	}
}

func TestRunRetentionAndRotation(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Unix(1800000000, 0)
	cutoff := now.Add(-90 * 24 * time.Hour).UnixMilli()
	id := strings.Repeat("a", 32)
	const timer = "test.timer"
	evidence := Evidence{Service: "one.service", Runs: []Run{{ID: id, End: cutoff, Result: "failed"}, {ID: strings.Repeat("b", 32), End: cutoff - 1, Result: "success"}}}
	var readErr error
	a := Archive{DB: db, Now: func() time.Time { return now }, Read: func(context.Context, string, string) (Evidence, error) { return evidence, readErr }}
	h, err := a.History(ctx, timer)
	if err != nil || len(h.Items) != 1 || h.Items[0].ID != id {
		t.Fatal(h, err)
	}
	if rows, err := a.RecentFailures(ctx); err != nil || len(rows) != 1 || rows[0] != (Failure{timer, cutoff}) {
		t.Fatal(rows, err)
	}
	check := func(state string) {
		t.Helper()
		l, err := a.Logs(ctx, timer, id)
		if err != nil || l.State != state {
			t.Fatal(l, err)
		}
	}
	check("missing")
	evidence.Lines = []Line{{1, "progress"}}
	check("available")
	evidence.Lines = nil
	evidence.Runs = nil
	check("expired")
	evidence.Service = "other.service"
	if _, err = a.Logs(ctx, timer, id); err != ErrTarget {
		t.Fatal("retarget", err)
	}
	if h, err = a.History(ctx, timer); err != nil || len(h.Items) != 0 {
		t.Fatal("old service", h, err)
	}
	evidence = Evidence{}
	readErr = errors.New("offline")
	if h, err = a.History(ctx, timer); err != nil || !h.Partial || len(h.Items) != 1 {
		t.Fatal(h, err)
	}
	now = now.Add(time.Millisecond)
	if _, err = a.Logs(ctx, timer, id); err != ErrTarget {
		t.Fatal("expired", err)
	}
	a.Days = 1
	if a.Cutoff() != now.Add(-24*time.Hour).UnixMilli() {
		t.Fatal("custom retention")
	}
	if err = schema.New(db).ExpireRuns(ctx, a.Cutoff()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = db.QueryRow("SELECT count(*) FROM task_runs").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestScheduleFailureEvidence(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Unix(1800000000, 0)
	d := Draft{Name: syntheticJob().Timer}
	e := Evidence{Service: d.service()}
	for i, status := range []string{"20", "21", "22", "23"} {
		r := Run{ID: strings.Repeat(string(rune('a'+i)), 32), Result: "unknown"}
		r.event(map[string]any{"MESSAGE_ID": "98e322203f7a4ed290d09fe03c09fe15", "COMMAND": "ExecStart", "EXIT_CODE": "exited", "EXIT_STATUS": status}, now.UnixMilli()-1)
		r.event(map[string]any{"MESSAGE_ID": "d9b373ed55a64feb8242e02dbe79a49c", "UNIT_RESULT": "exit-code"}, now.UnixMilli())
		e.Runs = append(e.Runs, r)
	}
	a := Archive{DB: db, Now: func() time.Time { return now }, Read: func(context.Context, string, string) (Evidence, error) { return e, nil }}
	for range 2 {
		h, err := a.History(ctx, d.Name)
		if err != nil || len(h.Items) != 4 {
			t.Fatal(h, err)
		}
		for _, r := range h.Items {
			if r.Result != "failed" || r.Exit == nil || *r.Exit < 20 || *r.Exit > 23 {
				t.Fatal(r)
			}
		}
	}
	pending, err := schema.New(db).PendingFailures(ctx, schema.PendingFailuresParams{Until: now.UnixMilli()})
	if err != nil || len(pending) != 4 {
		t.Fatal(pending, err)
	}
}
