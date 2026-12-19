package auth

import (
	"strings"
	"testing"
	"time"

	"qishu/internal/database/schema"
	"qishu/internal/modules/disks"
)

func TestSmartAlertEvidence(t *testing.T) {
	ctx := t.Context()
	s, now := fixture(t)
	token := signedIn(t, s, "test")
	p := defaultAlerts()
	delete(p.Rules, "smart")
	if err := (storedAlerts{Policy: p}).save(ctx, schema.New(s.db)); err != nil {
		t.Fatal(err)
	}
	p, err := s.Alerts(ctx, token)
	if err != nil || !p.valid() || p.Rules["smart"].Enabled {
		t.Fatal(p, err)
	}
	p.Rules["smart"] = AlertRule{Enabled: true, Level: "warning"}
	save := func() {
		t.Helper()
		if err := s.ChangeAlerts(ctx, token, p); err != nil {
			t.Fatal(err)
		}
		p.Revision++
	}
	save()
	id := strings.Repeat("a", 64)
	q := disks.Check{Name: "sda", Fingerprint: id}
	// 入队后强制状态保存失败，下一条异常仍应作为首次告警。
	if _, err := s.db.ExecContext(ctx, "CREATE TRIGGER reject_state BEFORE UPDATE ON alert_policy BEGIN SELECT RAISE(ABORT, 'test'); END"); err != nil {
		t.Fatal(err)
	}
	at := now.UnixMilli()
	bad := disks.Result{Code: "ok", Sequence: "1", Reading: &disks.Reading{At: at, State: "bad"}}
	if err := s.smartAlert(ctx, q, bad, at); err == nil {
		t.Fatal("expected rollback")
	}
	if _, err := s.db.ExecContext(ctx, "DROP TRIGGER reject_state"); err != nil {
		t.Fatal(err)
	}
	emit := func(code, state string, offset int64) {
		t.Helper()
		*now = now.Add(time.Second)
		at := now.UnixMilli()
		out := disks.Result{Code: code, Sequence: "1", Reading: &disks.Reading{At: at + offset, State: state}}
		if err := s.smartAlert(ctx, q, out, at-1000); err != nil {
			t.Fatal(err)
		}
	}
	emit("ok", "bad", 0)
	emit("ok", "good", -1000)
	emit("ok", "bad", 0)
	emit("ok", "bad", 0)
	emit("standby", "good", 0)
	emit("failed", "good", 0)
	emit("ok", "unknown", 0)
	emit("ok", "good", -2000)
	emit("ok", "good", 1)
	q.Fingerprint = strings.Repeat("b", 64)
	emit("ok", "good", 0)
	q.Name, q.Fingerprint = "sdb", id
	save()
	emit("ok", "good", 0)
	emit("ok", "good", 0)
	rows, err := s.Deliveries(ctx, token, 0)
	if err != nil || len(rows) != 3 || rows[1].Suppression != "repeat" || !strings.Contains(rows[0].Summary, "sdb 恢复") || !strings.Contains(rows[2].Summary, "sda 异常") || strings.Contains(rows[2].Summary, id) {
		t.Fatal(rows, err)
	}
	p.Start = now.Add(-time.Hour).Format("15:04")
	p.End = now.Add(time.Hour).Format("15:04")
	p.Recovery = false
	p.Routes["warning"] = Route{Inbox: true, Webhook: true}
	save()
	emit("ok", "bad", 0)
	emit("ok", "good", 0)
	rows, err = s.Deliveries(ctx, token, 0)
	if err != nil || len(rows) != 5 || rows[0].Channel != "webhook" || rows[0].Suppression != "disabled" || rows[1].Suppression != "quiet" {
		t.Fatal(rows, err)
	}
	inbox, err := s.Inbox(ctx, token, 0)
	if err != nil || len(inbox.Items) != 2 {
		t.Fatal(inbox, err)
	}
}

func TestSelfTestAlerts(t *testing.T) {
	ctx := t.Context()
	s, now := fixture(t)
	token := signedIn(t, s, "test")
	p, err := s.Alerts(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	p.Rules["smart"] = AlertRule{Enabled: true, Level: "warning"}
	if err = s.ChangeAlerts(ctx, token, p); err != nil {
		t.Fatal(err)
	}
	var h disks.TestHistory
	for i, state := range []string{"startFailed", "failed", "sleeping", "unknown", "passed", "running"} {
		h.Items = append(h.Items, disks.TestRecord{Timer: "manual", Run: "shared", Device: "sda", Target: strings.Repeat(string(rune('a'+i)), 64), State: state, At: now.UnixMilli()})
	}
	for range 2 {
		if err = s.testAlerts(ctx, h); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.Deliveries(ctx, token, 0)
	if err != nil || len(rows) != 2 || !strings.Contains(rows[0].Summary, "自检失败") || !strings.Contains(rows[1].Summary, "启动失败") || !strings.Contains(rows[1].Summary, "sda@") {
		t.Fatal(rows, err)
	}
}
