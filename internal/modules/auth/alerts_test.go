package auth

import (
	"context"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"qishu/internal/config"
	"qishu/internal/database/schema"
	"qishu/internal/modules/monitor"
	"qishu/internal/modules/tasks"
	"strings"
	"testing"
	"time"
)

func TestAlertContinuity(t *testing.T) {
	p := defaultAlerts()
	p.Rules["cpu"] = AlertRule{true, 90, 10, "critical"}
	var e evaluator
	high, low := new(90.), new(89.)
	var seq int64
	check := func(at int64, v *float64, want string) {
		t.Helper()
		seq++
		got := e.step(p, monitor.Sample{Sequence: seq, Interval: 5, Point: monitor.Point{At: at * 1000, CPU: v}}, at*1000)
		if want == "" && len(got) == 0 {
			return
		}
		if want == "" || len(got) != 1 || !strings.Contains(got[0].text+got[0].reason, want) {
			t.Fatal(at, got)
		}
	}
	check(5, high, "")
	check(10, low, "")
	check(15, high, "")
	check(20, nil, "")
	check(25, high, "")
	check(35, high, "")
	check(40, high, "")
	check(45, high, "alert")
	p.Revision++
	p.Bypass = true
	check(50, high, "repeat")
	check(55, high, "")
	check(60, nil, "")
	if got := e.step(p, monitor.Sample{Sequence: seq + 1, Interval: 5, Point: monitor.Point{At: 65000, CPU: low}}, 80000); len(got) != 0 {
		t.Fatal(got)
	}
	check(85, low, "recovered")
	check(90, low, "")
	check(95, high, "")
	check(100, high, "")
	check(105, high, "alert")
	p.Recovery = false
	check(110, low, "")
	check(115, high, "")
	e = evaluator{}
	check(125, high, "")
}
func TestAlertSources(t *testing.T) {
	p := defaultAlerts()
	p.Rules["temperature"] = AlertRule{true, 70, 0, "info"}
	p.Rules["collection"] = AlertRule{true, 0, 0, "warning"}
	var e evaluator
	x := monitor.Sample{Interval: 5, Point: monitor.Point{Used: new(0.), Load: []float64{0}}}
	step := func(state string, n int) {
		t.Helper()
		x.Sequence++
		x.Point.At += 5000
		x.Sensors = []monitor.Sensor{{Name: "cpu1", State: state, Celsius: new(80.), At: &x.Point.At}, {Name: "cpu2", State: state, Celsius: new(75.), At: &x.Point.At}, {Name: "disk", State: "sleeping", Celsius: new(90.)}}
		if got := e.step(p, x, x.Point.At); len(got) != n {
			t.Fatal(got)
		}
	}
	step("unknown", 0)
	step("failed", 2)
	step("unknown", 0)
	step("ok", 4)
}
func TestAlertReconcile(t *testing.T) {
	ctx := t.Context()
	s, now := fixture(t)
	*now = time.Date(now.Year(), now.Month(), now.Day(), 23, 55, 0, 0, now.Location())
	// 新建会话以免测试时间调整导致空闲过期。
	token := signedIn(t, s, "test")
	p := defaultAlerts()
	p.Start, p.End, p.Bypass = "23:00", "06:00", true
	if !p.quiet(*now, "info") || !p.quiet(now.Add(time.Hour), "warning") || p.quiet(now.Add(365*time.Minute), "warning") || p.quiet(*now, "critical") {
		t.Fatal("quiet hours")
	}
	p.Rules["task"] = AlertRule{true, 0, 0, "critical"}
	p.Routes["critical"] = Route{Inbox: true, Webhook: true}
	if err := s.ChangeAlerts(ctx, token, p); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeAlerts(ctx, token, p); err != config.Conflict {
		t.Fatal(err)
	}
	p.Revision++
	received := make(chan string, 10)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { b, _ := io.ReadAll(r.Body); received <- string(b) }))
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	sender := channelSender{lookup: publicLookup, roots: roots, timeout: time.Second, dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "8.8.8.8:443" {
			t.Fatal(address)
		}
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}}
	for _, c := range []ChannelConfig{{Kind: "webhook", Endpoint: "https://example.com/test"}, {Kind: "smtp", Endpoint: "example.com", Sender: "test@example.com", Recipient: "sample@example.com"}} {
		r, err := s.ChangeChannel(ctx, token, ChannelChange{Action: "create", ChannelConfig: c})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.ChangeChannel(ctx, token, ChannelChange{Action: "enable", ID: r.ID, Confirmed: true}); err != nil {
			t.Fatal(err)
		}
	}
	s.TaskArchive.Now = s.now
	s.TaskArchive.Read = func(_ context.Context, name string, _ string) (tasks.Evidence, error) {
		if name == "c.timer" {
			return tasks.Evidence{Service: "other.service", Runs: []tasks.Run{{ID: strings.Repeat("c", 32), Result: "failed", End: now.UnixMilli()}}}, nil
		}
		return tasks.Evidence{Service: "test.service", Runs: []tasks.Run{{ID: strings.Repeat("a", 32), Result: "failed", End: now.UnixMilli()}, {ID: strings.Repeat("b", 32), Result: "unknown", End: now.UnixMilli()}}}, nil
	}
	for _, name := range []string{"a.timer", "b.timer", "c.timer"} {
		if _, err := s.TaskArchive.History(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		restarted := New(s.db, config.Config{Mode: "native"})
		restarted.now = s.now
		restarted.TaskArchive.Now = s.now
		restarted.sender = sender
		restarted.ReconcileFailures(ctx)
		if err := restarted.drainAlerts(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(received) != 1 {
		t.Fatal(len(received))
	}
	if body := <-received; !strings.Contains(body, "(2) test.service, other.service") {
		t.Fatal(body)
	}
	inbox, err := s.Inbox(ctx, token, 0)
	if err != nil || inbox.Unread != 1 {
		t.Fatal(inbox, err)
	}
	s.sender = sender
	for _, v := range []alert{{"info", "cpu", ""}, {"critical", "load", "repeat"}, {"critical", "mock", ""}} {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.enqueue(ctx, schema.New(tx), p, v, *now, false); err != nil || tx.Commit() != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.Deliveries(ctx, token, 0)
	if err != nil || len(received) != 0 || len(rows) != 7 || rows[0].Result != "suppressed" || rows[2].Suppression != "repeat" || rows[4].Suppression != "quiet" || rows[5].Result != "success" || rows[5].Instance != 1 {
		t.Fatal(rows, err)
	}
}

func TestCollectionRequiresEvidence(t *testing.T) {
	p := defaultAlerts()
	p.Rules["collection"] = AlertRule{true, 0, 0, "warning"}
	var e evaluator
	x := monitor.Sample{Interval: 5}
	for i, want := range []int{0, 1, 0, 1} {
		x.Point.At += 5000
		x.Sequence++
		x.MemoryFailed = i == 1
		if i == 3 {
			x.Point.Used = new(0.)
		}
		if got := e.step(p, x, x.Point.At); len(got) != want {
			t.Fatal(i, got)
		}
	}
}

func TestAlertPolicyValidation(t *testing.T) {
	p := defaultAlerts()
	p.Start, p.End = "24:00", "07:00"
	if p.valid() {
		t.Fatal("invalid time")
	}
	p.Start = "22:00"
	p.Rules["memory"] = AlertRule{true, 101, 1, "info"}
	if p.valid() {
		t.Fatal("invalid percentage")
	}
	p = defaultAlerts()
	p.Routes["warning"] = Route{}
	if p.valid() {
		t.Fatal("empty route")
	}
}

func TestAlertCrashBoundary(t *testing.T) {
	ctx := t.Context()
	s, now := fixture(t)
	s.policy.Mode = "native"
	token := signedIn(t, s, "test")
	p := defaultAlerts()
	p.Rules["task"] = AlertRule{true, 0, 0, "warning"}
	p.Routes["warning"] = Route{Webhook: true}
	if err := s.ChangeAlerts(ctx, token, p); err != nil {
		t.Fatal(err)
	}
	change := func(action string, id int64) {
		t.Helper()
		if _, err := s.ChangeChannel(ctx, token, ChannelChange{Action: action, ID: id, Confirmed: true}); err != nil {
			t.Fatal(err)
		}
	}
	for range 4 {
		r, err := s.ChangeChannel(ctx, token, ChannelChange{Action: "create", ChannelConfig: ChannelConfig{Kind: "webhook", Endpoint: "https://example.com/test"}})
		if err != nil {
			t.Fatal(err)
		}
		change("enable", r.ID)
	}
	s.TaskArchive.Now = s.now
	if _, err := s.db.Exec("INSERT INTO task_runs(timer,service,invocation,started,ended,result) VALUES('a.timer','a.service',?,0,?,'failed')", strings.Repeat("a", 32), now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("CREATE TRIGGER interrupt BEFORE INSERT ON delivery_instances WHEN NEW.instance=2 BEGIN SELECT RAISE(ABORT,'interrupt'); END"); err != nil {
		t.Fatal(err)
	}
	if s.queueFailures(ctx) == nil {
		t.Fatal("expected rollback")
	}
	if _, err := s.db.Exec("DROP TRIGGER interrupt"); err != nil {
		t.Fatal(err)
	}
	if err := s.queueFailures(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Deliveries(ctx, token, 0)
	if err != nil || len(rows) != 4 || rows[0].Result != "pending" {
		t.Fatal(rows, err)
	}
	if _, row, err := s.claimAlert(ctx); err != nil || row.ID != 4 {
		t.Fatal(row.ID, err)
	}
	change("disable", 2)
	change("enable", 2)
	change("delete", 3)
	calls := 0
	for range 2 {
		r := New(s.db, config.Config{Mode: "native"})
		r.now = s.now
		r.TaskArchive.Now = s.now
		r.sender = channelSender{lookup: publicLookup, timeout: time.Second, dial: func(context.Context, string, string) (net.Conn, error) { calls++; return nil, io.EOF }}
		if err := r.queueFailures(ctx); err != nil {
			t.Fatal(err)
		}
		if err := r.drainAlerts(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rows, err = s.Deliveries(ctx, token, 0)
	if err != nil || len(rows) != 4 || calls != 1 || rows[3].Result != "unknown" || rows[2].Suppression != "disabled" || rows[1].Suppression != "disabled" || rows[0].Result != "failed" {
		t.Fatal(rows, calls, err)
	}
}

func TestAlertEvaluationRollback(t *testing.T) {
	ctx := t.Context()
	s, now := fixture(t)
	token := signedIn(t, s, "test")
	p := defaultAlerts()
	for _, k := range []string{"cpu", "memory"} {
		p.Rules[k] = AlertRule{true, 90, 0, "warning"}
	}
	if err := s.ChangeAlerts(ctx, token, p); err != nil {
		t.Fatal(err)
	}
	var e evaluator
	for i, v := range []float64{95, 50} {
		*now = now.Add(time.Second)
		x := monitor.Sample{Sequence: int64(i + 1), Interval: 5, Point: monitor.Point{At: now.UnixMilli(), CPU: &v, Used: &v}}
		if _, err := s.db.Exec("CREATE TRIGGER interrupt BEFORE INSERT ON alert_details WHEN NEW.summary LIKE '%memory%' BEGIN SELECT RAISE(ABORT,'interrupt'); END"); err != nil {
			t.Fatal(err)
		}
		if s.evaluate(ctx, &e, x) == nil {
			t.Fatal("expected rollback")
		}
		if _, err := s.db.Exec("DROP TRIGGER interrupt"); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := s.evaluate(ctx, &e, x); err != nil {
				t.Fatal(err)
			}
		}
		rows, err := s.Deliveries(ctx, token, 0)
		if err != nil || len(rows) != 2*(i+1) || rows[0].Result != "success" {
			t.Fatal(rows, err)
		}
	}
}
