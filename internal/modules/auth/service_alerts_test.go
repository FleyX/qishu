package auth

import (
	"context"
	"testing"

	"qishu/internal/database/schema"
	"qishu/internal/modules/services"
)

func TestServiceAlerts(t *testing.T) {
	ctx := t.Context()
	s, _ := fixture(t)
	token := signedIn(t, s, "test")
	p := defaultAlerts()
	task := AlertRule{Enabled: true, Level: "critical"}
	p.Rules["task"] = task
	delete(p.Rules, "service")
	p.Services = nil
	if err := (storedAlerts{Policy: p, Since: 123}).save(ctx, schema.New(s.db)); err != nil {
		t.Fatal(err)
	}
	p, err := s.Alerts(ctx, token)
	if err != nil || !p.Rules["service"].Enabled || p.Rules["task"] != task {
		t.Fatal(err, p)
	}
	p.Services["watch.service"] = "watch"
	p.Services["skip.service"] = "ignore"
	save := func() {
		t.Helper()
		if err := s.ChangeAlerts(ctx, token, p); err != nil {
			t.Fatal(err)
		}
		p.Revision++
	}
	save()
	check := func(rev int64, name string, state services.State, count int, last string) {
		t.Helper()
		if err := s.serviceAlerts(ctx, rev, map[string]services.Observation{name: {State: state}}); err != nil {
			t.Fatal(err)
		}
		rows, err := s.Deliveries(ctx, token, 0)
		if err != nil || len(rows) != count || count > 0 && rows[0].Suppression != last {
			t.Fatal(err, rows)
		}
	}
	check(0, "demo.service", services.Failed, 0, "")
	check(1, "skip.service", services.Failed, 0, "")
	check(1, "demo.service", services.Stopped, 0, "")
	check(1, "demo.service", services.Failed, 1, "")
	check(1, "demo.service", "", 1, "")
	check(1, "demo.service", services.Stopped, 1, "")
	check(1, "demo.service", services.Failed, 2, "repeat")
	check(1, "demo.service", services.Failed, 2, "repeat")
	check(1, "demo.service", services.Healthy, 3, "")
	check(1, "watch.service", services.Stopped, 4, "")
	check(1, "watch.service", services.Stopped, 5, "repeat")
	if names, err := s.StoppedAlerts(ctx); err != nil || len(names) != 1 || names[0] != "watch.service" {
		t.Fatal(names, err)
	}
	delete(p.Services, "watch.service")
	save()
	if names, err := s.StoppedAlerts(ctx); err != nil || names == nil || len(names) != 0 {
		t.Fatal(names, err)
	}
	check(2, "watch.service", services.Healthy, 5, "repeat")
	check(2, "watch.service", services.Failed, 6, "")
	p.Services["watch.service"] = "watch"
	save()
	check(3, "watch.service", services.Failed, 7, "repeat")
	delete(p.Services, "watch.service")
	save()
	check(4, "watch.service", services.Failed, 7, "repeat")
	check(4, "watch.service", services.Healthy, 8, "")
	p.Services["watch.service"] = "watch"
	save()
	check(5, "watch.service", services.Stopped, 9, "")
	check(5, "watch.service", services.Failed, 10, "")
	p.Services["watch.service"] = "ignore"
	save()
	delete(p.Services, "watch.service")
	p.Start, p.End = "00:00", "23:59"
	save()
	check(7, "watch.service", services.Healthy, 10, "")
	check(7, "demo.service", services.Failed, 11, "quiet")
	p.Recovery = false
	save()
	check(8, "demo.service", services.Healthy, 11, "quiet")
	check(8, "demo.service", services.Failed, 12, "quiet")
	a, err := readAlerts(ctx, schema.New(s.db))
	if err != nil || a.Since != 123 || a.Policy.Rules["task"] != task {
		t.Fatal(err, a)
	}
}

func TestConfirmedStopAlerts(t *testing.T) {
	ctx := t.Context()
	s, _ := fixture(t)
	token := signedIn(t, s, "test")
	s.policy.Mode = "native"
	const name = "demo.service"
	p := defaultAlerts()
	p.Services[name] = "watch"
	if err := s.ChangeAlerts(ctx, token, p); err != nil {
		t.Fatal(err)
	}
	stop := func(code, stamp string) {
		t.Helper()
		s.ServiceOperation = func(context.Context, services.Frame) services.Result {
			return services.Result{Code: code, StopStamp: stamp}
		}
		out, err := s.Services(ctx, token, "test", "", "", services.Request{Name: name, Action: "stop", Confirmed: true, Ticket: "AAAAAAAAAAAAAAAAAAAAAAAAAA"})
		if err != nil || out.Code != code || out.StopStamp != "" {
			t.Fatal(err, out)
		}
	}
	sample := func(state services.State, stamp string, count int) {
		t.Helper()
		err := s.sampleServices(ctx, func(_ context.Context, targets []string) (map[string]services.Observation, error) {
			if len(targets) != 1 || targets[0] != name {
				t.Fatal(targets)
			}
			return map[string]services.Observation{name: {State: state, StopStamp: stamp}}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		rows, err := s.Deliveries(ctx, token, 0)
		if err != nil || len(rows) != count {
			t.Fatal(err, rows)
		}
	}
	stop("ok", "100")
	sample(services.Stopped, "100", 0)
	sample(services.Stopped, "100", 0)
	sample(services.Stopped, "200", 1)
	sample(services.Healthy, "", 2)
	stop("ok", "300")
	sample(services.Failed, "", 3)
	sample(services.Healthy, "", 4)
	stop("partial", "400")
	sample(services.Stopped, "400", 5)
	sample(services.Healthy, "", 6)

	// 单元可能在 Helper 回读前或下一轮采样前被回收，零值不能证明停止意图。
	stop("ok", "0")
	sample(services.Stopped, "0", 7)
	sample(services.Healthy, "", 8)
	stop("ok", "500")
	sample(services.Stopped, "500", 8)
	sample(services.Stopped, "0", 9)
	sample(services.Stopped, "500", 10)
}
