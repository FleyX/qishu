package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"strings"
	"time"

	"qishu/internal/config"
	"qishu/internal/database/schema"
	"qishu/internal/modules/monitor"
	"qishu/internal/modules/services"
)

type AlertRule struct {
	Enabled   bool    `json:"enabled"`
	Threshold float64 `json:"threshold"`
	Seconds   int64   `json:"seconds"`
	Level     string  `json:"level"`
}
type Route struct {
	Inbox    bool `json:"inbox"`
	Webhook  bool `json:"webhook"`
	SMTP     bool `json:"smtp"`
	WeCom    bool `json:"wecom"`
	DingTalk bool `json:"dingtalk"`
	Feishu   bool `json:"feishu"`
	Telegram bool `json:"telegram"`
	Bark     bool `json:"bark"`
}

func (r Route) externalKinds() []string {
	var kinds []string
	for _, target := range []struct {
		kind    string
		enabled bool
	}{
		{"webhook", r.Webhook},
		{"smtp", r.SMTP},
		{"wecom", r.WeCom},
		{"dingtalk", r.DingTalk},
		{"feishu", r.Feishu},
		{"telegram", r.Telegram},
		{"bark", r.Bark},
	} {
		if target.enabled {
			kinds = append(kinds, target.kind)
		}
	}
	return kinds
}

type AlertPolicy struct {
	Services map[string]string    `json:"services"`
	Revision int64                `json:"revision"`
	Rules    map[string]AlertRule `json:"rules"`
	Routes   map[string]Route     `json:"routes"`
	Start    string               `json:"start"`
	End      string               `json:"end"`
	Bypass   bool                 `json:"bypass"`
	Recovery bool                 `json:"recovery"`
}
type storedAlerts struct {
	ServiceIncidents map[string]serviceIncident `json:",omitempty"`
	Goals            map[string]goalRecord      `json:",omitempty"`
	Policy           AlertPolicy
	Since            int64
	SMART            map[string]smartIncident `json:",omitempty"`
	TestFailures     map[string]bool          `json:",omitempty"`
	TestSince        int64                    `json:",omitempty"`
}

func defaultAlerts() AlertPolicy {
	p := AlertPolicy{Services: map[string]string{}, Recovery: true, Rules: map[string]AlertRule{}, Routes: map[string]Route{}}
	for _, level := range []string{"info", "warning", "critical"} {
		p.Routes[level] = Route{Inbox: true}
	}
	for k, v := range map[string]float64{"cpu": 90, "memory": 90, "load": 8, "temperature": 85, "collection": 0, "task": 0, "smart": 0, "protection": 0} {
		r := AlertRule{Threshold: v, Level: "warning"}
		if v > 0 {
			r.Seconds = 60
		}
		p.Rules[k] = r
	}
	p.Rules["service"] = AlertRule{Enabled: true, Level: "warning"}
	return p
}
func (p AlertPolicy) valid() bool {
	if p.Services == nil || len(p.Services) > 256 {
		return false
	}
	for name, mode := range p.Services {
		if !services.AlertName(name) || (mode != "watch" && mode != "ignore") {
			return false
		}
	}
	if p.Start != "" || p.End != "" {
		for _, v := range []string{p.Start, p.End} {
			if _, err := time.Parse("15:04", v); err != nil || len(v) != 5 {
				return false
			}
		}
		if p.Start == p.End {
			return false
		}
	}
	d := defaultAlerts()
	if len(d.Rules) != len(p.Rules) || len(d.Routes) != len(p.Routes) {
		return false
	}
	for k := range d.Routes {
		if p.Routes[k] == (Route{}) {
			return false
		}
	}
	for k, base := range d.Rules {
		r := p.Rules[k]
		if _, ok := p.Routes[r.Level]; !ok || r.Seconds < 0 || r.Seconds > 86400 || math.IsNaN(r.Threshold) || r.Threshold < 0 || r.Threshold > 1000000 {
			return false
		}
		if base.Threshold == 0 {
			if r.Threshold != 0 || r.Seconds != 0 {
				return false
			}
		} else if r.Threshold == 0 || k != "load" && k != "temperature" && r.Threshold > 100 || k == "temperature" && r.Threshold > 300 {
			return false
		}
	}
	return true
}
func readAlerts(ctx context.Context, q *schema.Queries) (storedAlerts, error) {
	var a storedAlerts
	raw, err := q.AlertPolicy(ctx)
	if err == sql.ErrNoRows {
		return storedAlerts{Policy: defaultAlerts()}, nil
	}
	if err != nil {
		return a, err
	}
	if json.Unmarshal([]byte(raw), &a) != nil {
		return a, Invalid
	}
	// 旧策略升级后也默认监控 failed。
	if _, ok := a.Policy.Rules["service"]; !ok && a.Policy.Rules != nil {
		a.Policy.Rules["service"] = defaultAlerts().Rules["service"]
		a.Policy.Services = map[string]string{}
	}
	if _, ok := a.Policy.Rules["smart"]; !ok && a.Policy.Rules != nil {
		a.Policy.Rules["smart"] = defaultAlerts().Rules["smart"]
	}
	if _, ok := a.Policy.Rules["protection"]; !ok && a.Policy.Rules != nil {
		a.Policy.Rules["protection"] = defaultAlerts().Rules["protection"]
	}
	if !a.Policy.valid() {
		return a, Invalid
	}
	return a, nil
}
func (s *Service) Alerts(ctx context.Context, token string) (AlertPolicy, error) {
	var a storedAlerts
	err := s.adminTx(ctx, token, event{"?", "alerts", "-"}, false, func(q *schema.Queries) error {
		var e error
		a, e = readAlerts(ctx, q)
		return e
	})
	return a.Policy, err
}
func (s *Service) ChangeAlerts(ctx context.Context, token string, p AlertPolicy) error {
	return s.adminTx(ctx, token, event{"?", "alert_change", "alerts"}, true, func(q *schema.Queries) error {
		if !p.valid() {
			return Invalid
		}
		a, err := readAlerts(ctx, q)
		if err != nil {
			return err
		}
		if a.Policy.Revision != p.Revision {
			return config.Conflict
		}
		if !a.Policy.Rules["task"].Enabled {
			a.Since = s.now().UnixMilli()
		}
		p.Revision++
		for name, incident := range a.ServiceIncidents {
			if !p.Rules["service"].Enabled || p.Services[name] == "ignore" || incident.Cause == services.Stopped && p.Services[name] != "watch" {
				delete(a.ServiceIncidents, name)
			}
		}
		if !a.Policy.Rules["smart"].Enabled && p.Rules["smart"].Enabled {
			a.TestSince = s.now().UnixMilli()
		}
		a.Policy = p
		if !p.Rules["protection"].Enabled {
			for id, v := range a.Goals {
				v.Incident = [3]int{}
				a.Goals[id] = v
			}
		}
		if !p.Rules["smart"].Enabled {
			a.SMART = nil
		}
		return a.save(ctx, q)
	})
}
func (a storedAlerts) save(ctx context.Context, q *schema.Queries) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return q.SaveAlertPolicy(ctx, string(b))
}
func (p AlertPolicy) quiet(now time.Time, level string) bool {
	if p.Start == "" || level == "critical" && p.Bypass {
		return false
	}
	at := now.Format("15:04")
	if p.Start > p.End {
		return at >= p.Start || at < p.End
	}
	return at >= p.Start && at < p.End
}

type incident struct {
	since            int64
	active, reported bool
}
type evaluator struct {
	seq, last int64
	rules     map[string]AlertRule
	states    map[string]incident
}
type alert struct{ level, text, reason string }

func (e *evaluator) step(p AlertPolicy, x monitor.Sample, now int64) []alert {
	at := x.Point.At
	// 仅修改渠道或免打扰时，仍是同一异常。
	for key := range e.states {
		kind, _, _ := strings.Cut(key, " ")
		old, r := e.rules[kind], p.Rules[kind]
		if !r.Enabled || old.Threshold != r.Threshold || old.Seconds != r.Seconds {
			delete(e.states, key)
		}
	}
	e.rules = p.Rules
	fresh := at > 0 && at <= now && now-at <= x.Interval*1000 && at > e.last
	continuous := fresh && x.Sequence == e.seq+1 && at-e.last <= x.Interval*1000+1000
	e.seq = x.Sequence
	if fresh {
		e.last = at
	}
	next := map[string]incident{}
	var events []alert
	observe := func(kind, name string, v *float64) {
		r := p.Rules[kind]
		if !fresh || !r.Enabled || v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
			return
		}
		key := kind + " " + name
		state := e.states[key]
		if *v < r.Threshold || kind == "collection" && *v == 0 {
			delete(e.states, key)
			if state.active && p.Recovery {
				events = append(events, alert{r.Level, key + " 恢复 / recovered", ""})
			}
			return
		}
		if !continuous || state.since == 0 {
			state.since = at
		}
		if at-state.since >= r.Seconds*1000 && !state.reported {
			reason := ""
			if state.active {
				reason = "repeat"
				state.reported = true
			}
			state.active = true
			events = append(events, alert{r.Level, fmt.Sprintf("%s 异常 / alert (%.2f)", key, *v), reason})
		}
		next[key] = state
	}
	collect := func(name string, failed bool) {
		v := 0.
		if failed {
			v = 1
		}
		observe("collection", name, &v)
	}
	point := x.Point
	observe("cpu", "%", point.CPU)
	observe("memory", "%", point.Used)
	if len(point.Load) > 0 {
		observe("load", "1m", &point.Load[0])
	}
	if point.CPU != nil || x.CPUFailed {
		collect("cpu", x.CPUFailed)
	}
	if point.Used != nil || x.MemoryFailed {
		collect("memory", x.MemoryFailed)
	}
	if len(point.Load) > 0 || x.LoadFailed {
		collect("load", x.LoadFailed)
	}
	if point.Network.Devices != nil || point.Network.Partial {
		collect("network", point.Network.Partial)
	}
	if point.Disks.Devices != nil || point.Disks.Partial {
		collect("disk", point.Disks.Partial)
	}
	for _, sensor := range x.Sensors {
		if sensor.State == "failed" {
			collect("sensor "+sensor.Name, true)
		}
		if sensor.State == "ok" && sensor.At != nil && *sensor.At == at && sensor.Celsius != nil {
			collect("sensor "+sensor.Name, false)
			observe("temperature", sensor.Name, sensor.Celsius)
		}
	}
	// 缺口只清除待触发计时，已告警的资源仍需正常样本证明恢复。
	for k, v := range e.states {
		if _, ok := next[k]; !ok && v.active {
			v.since = 0
			next[k] = v
		}
	}
	e.states = next
	return events
}
func (s *Service) RunAlerts(ctx context.Context, samples <-chan monitor.Sample) {
	var e evaluator
	for {
		select {
		case <-ctx.Done():
			return
		case x, ok := <-samples:
			if !ok {
				return
			}
			for attempt := 0; ctx.Err() == nil; attempt++ {
				if err := s.evaluate(ctx, &e, x); err == nil {
					break
				}
				if attempt == 0 {
					slog.Error("alert evaluation failed")
				}
				if s.now().UnixMilli()-x.Point.At >= x.Interval*1000 {
					break
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(250 * time.Millisecond):
				}

			}
		}
	}
}

// 同一采样的全部事件一起提交，回滚时保留上次确认的状态。
func (s *Service) evaluate(ctx context.Context, e *evaluator, x monitor.Sample) error {
	native := s.nativeDelivery()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	a, err := readAlerts(ctx, q)
	if err != nil {
		return err
	}
	next := *e
	next.states = maps.Clone(e.states)
	now := s.now()
	for _, v := range next.step(a.Policy, x, now.UnixMilli()) {
		if err = s.enqueue(ctx, q, a.Policy, v, now, native); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	*e = next
	return nil
}

func (s *Service) ReconcileFailures(ctx context.Context) {
	if err := s.queueFailures(ctx); err != nil && ctx.Err() == nil {
		slog.Error("task alert reconciliation failed")
	}
}
func (s *Service) queueFailures(ctx context.Context) error {
	native := s.nativeDelivery()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	now := s.now()
	a, err := readAlerts(ctx, q)
	if err != nil {
		return err
	}
	p := a.Policy
	r := p.Rules["task"]
	if !r.Enabled {
		return nil
	}
	rows, err := q.PendingFailures(ctx, schema.PendingFailuresParams{Since: max(a.Since, s.TaskArchive.Cutoff()), Until: now.UnixMilli()})
	if err != nil || len(rows) == 0 {
		return err
	}
	var names []string
	for i, row := range rows {
		if err = q.ClaimFailure(ctx, schema.ClaimFailureParams(row)); err != nil {
			return err
		}
		if i < 8 {
			names = append(names, row.Service)
		}
	}
	v := alert{r.Level, fmt.Sprintf("任务失败 / task failures (%d) %s", len(rows), strings.Join(names, ", ")), ""}
	if err = s.enqueue(ctx, q, p, v, now, native); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Service) enqueue(ctx context.Context, q *schema.Queries, p AlertPolicy, v alert, now time.Time, native bool) error {
	var err error
	summary := "[" + v.level + "] " + v.text
	if v.reason == "" && p.quiet(now, v.level) {
		v.reason = "quiet"
	}
	route := p.Routes[v.level]
	record := func(kind, reason string, id int64) error {
		delivery := schema.AddDeliveryParams{CreatedAt: now.UnixMilli(), Channel: kind, Result: "suppressed"}
		phase := ""
		if reason == "" {
			if native {
				phase = "pending"
			} else {
				delivery.Reason = "unavailable"
			}
		}
		if err := q.AddDelivery(ctx, delivery); err != nil {
			return err
		}
		if err := q.AlertDetail(ctx, schema.AlertDetailParams{Phase: phase, Summary: summary, Suppression: reason}); err != nil {
			return err
		}
		if id != 0 {
			return q.AddInstanceDelivery(ctx, schema.AddInstanceDeliveryParams{Instance: id})
		}
		return nil
	}
	if route.Inbox {
		if v.reason != "" {
			err = record("inbox", v.reason, 0)
		} else {
			err = distribute(ctx, q, now.UnixMilli(), "admin", summary)
			if err == nil {
				err = q.AlertDetail(ctx, schema.AlertDetailParams{Summary: summary})
			}
		}
		if err != nil {
			return err
		}
	}

	if kinds := route.externalKinds(); len(kinds) > 0 {
		rows, err := q.Channels(ctx)
		if err != nil {
			return err
		}
		for _, kind := range kinds {
			found := false
			for _, row := range rows {
				if row.Kind != kind || row.Enabled == 0 {
					continue
				}
				found = true
				if err = record(kind, v.reason, row.ID); err != nil {
					return err
				}
			}
			if !found {
				if err = record(kind, "disabled", 0); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// 只有尚未开始的实例可领取。网络调用前提交未知状态，重启后不猜测远端是否收件。
func (s *Service) claimAlert(ctx context.Context) (item schema.NextAlertRow, row schema.Channel, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	q := schema.New(tx)
	item, err = q.NextAlert(ctx)
	if err != nil {
		return
	}
	row, err = q.Channel(ctx, item.Instance)
	if err != nil && err != sql.ErrNoRows {
		return
	}
	phase := schema.AlertPhaseParams{Delivery: item.Delivery, Phase: "unknown"}
	if row.Enabled == 0 {
		phase.Phase = ""
		phase.Suppression = "disabled"
	}
	if err = q.AlertPhase(ctx, phase); err != nil {
		return
	}
	err = tx.Commit()
	return
}

func (s *Service) drainAlerts(ctx context.Context) error {
	for ctx.Err() == nil {
		item, row, err := s.claimAlert(ctx)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if row.Enabled == 0 {
			continue
		}
		out := s.sendChannel(ctx, row, item.Summary)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err = s.finishAlert(ctx, item.Delivery, out); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (s *Service) finishAlert(ctx context.Context, id int64, out ChannelResult) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	if err = q.FinishAlert(ctx, schema.FinishAlertParams{ID: id, Result: out.Result, Reason: out.Reason}); err != nil {
		return err
	}
	if err = q.AlertPhase(ctx, schema.AlertPhaseParams{Delivery: id}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) RunDeliveries(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if err := s.drainAlerts(ctx); err != nil && ctx.Err() == nil {
			slog.Error("alert delivery unavailable")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
