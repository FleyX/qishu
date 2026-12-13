package auth

import (
	"qishu/internal/config"
	"qishu/internal/database/schema"
	"qishu/internal/modules/tasks"
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
	"time"
)

func TestGoalLifecycle(t *testing.T) {
	s, now := fixture(t)
	ctx := t.Context()
	token := signedIn(t, s, "test")
	p := defaultAlerts()
	delete(p.Rules, "protection")
	if err := (storedAlerts{Policy: p}).save(ctx, schema.New(s.db)); err != nil {
		t.Fatal(err)
	}
	p, err := s.Alerts(ctx, token)
	if err != nil || p.Rules["protection"].Enabled {
		t.Fatal(err)
	}
	p.Rules["protection"] = AlertRule{Enabled: true, Level: "warning"}
	if err = s.ChangeAlerts(ctx, token, p); err != nil {
		t.Fatal(err)
	}
	points := map[string]zfs.PointIdentity{"pool/a": {PoolID: "1", GUID: "2", TXG: "3"}}
	id := tasks.GoalIdentity(points["pool/a"])
	excluded := true
	revision := int64(0)
	c := GoalChange{Dataset: "pool/a", Identity: id, Revision: &revision, Hours: [3]*int64{new(int64(1)), new(int64), new(int64)}, Excluded: &excluded}
	save := func() {
		t.Helper()
		if err := s.saveGoal(ctx, token, c, points); err != nil {
			t.Fatal(err)
		}
		revision++
	}
	save()
	old := now.Add(-2 * time.Hour).UnixMilli()
	emit := func(at int64) {
		t.Helper()
		a, e := readAlerts(ctx, schema.New(s.db))
		if e != nil {
			t.Fatal(e)
		}
		out := tasks.Overview{Rows: []*tasks.Coverage{{Dataset: c.Dataset, Identity: id, Created: at}}}
		if err := s.goalAlerts(ctx, out, a); err != nil {
			t.Fatal(err)
		}
	}
	emit(old)
	excluded = false
	save()
	revision--
	if err = s.saveGoal(ctx, token, c, points); err != config.Conflict {
		t.Fatal(err)
	}
	revision++
	emit(old)
	emit(old)
	emit(old)
	emit(0)
	emit(now.UnixMilli() + 1)
	emit(now.UnixMilli())
	emit(now.UnixMilli())
	rows, err := s.Deliveries(ctx, token, 0)
	if err != nil || len(rows) != 3 || rows[1].Suppression != "repeat" || !strings.Contains(rows[0].Summary, "recovered") || !strings.Contains(rows[2].Summary, "overdue") || strings.Contains(rows[2].Summary, id) {
		t.Fatal(rows, err)
	}
	// 现存快照被删后仍以启用时间为界。调整其他目标不能推迟告警。
	*now = now.Add(time.Hour)
	*c.Hours[1] = 8
	save()
	expect := func(count int) {
		t.Helper()
		rows, err := s.Deliveries(ctx, token, 0)
		if err != nil || len(rows) != count {
			t.Fatal(rows, err)
		}
	}
	emit(0)
	expect(3)
	*now = now.Add(time.Millisecond)
	emit(0)
	emit(0)
	emit(0)
	emit(now.UnixMilli() + 1)
	expect(5)
	excluded = true
	save()
	emit(0)
	excluded = false
	save()
	emit(0)
	expect(5)
	*now = now.Add(time.Hour + time.Millisecond)
	emit(0)
	expect(6)
	emit(now.UnixMilli())
	expect(7)
	points[c.Dataset] = zfs.PointIdentity{PoolID: "1", GUID: "4", TXG: "3"}
	if err = s.saveGoal(ctx, token, c, points); err != config.Conflict {
		t.Fatal(err)
	}
	*now = now.Add(8 * 24 * time.Hour)
	if err = s.saveGoal(ctx, token, c, points); err != Unauthorized {
		t.Fatal(err)
	}
}
