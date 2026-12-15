package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"qishu/internal/database/schema"
	"qishu/internal/modules/power"
	"strings"
	"time"
)

func (s *Service) Power(ctx context.Context, token, source, password, confirm string, q power.Request) (out power.Result, err error) {
	e := event{"?", "powerRequest", "-"}
	defer s.failed(ctx, &e, &err)
	db := schema.New(s.db)
	a, err := s.account(ctx, db, token)
	if err != nil {
		return out, err
	}
	e.actor = a.Username
	if a.Role != "admin" {
		return out, Forbidden
	}
	f := power.Frame{Admin: true, Owner: fmt.Sprintf("%x", sha256.Sum256([]byte("power:"+token))), Query: q, Target: confirm}
	if q.Ticket != "" && (password == "" || confirm != q.Host || !q.Confirmed) {
		return out, Confirmation
	}
	if !f.Valid() || !q.Confirmed && password != "" {
		return out, Invalid
	}
	if q.Confirmed {
		e.action = "power_" + q.Action
		e.target = q.Host + " " + q.Boot[:16] + " " + rand.Text()[:16]
		if q.At != 0 {
			e.target += " " + time.Unix(q.At, 0).UTC().Format(time.RFC3339)
		}
		if q.PlanID != "" {
			e.target += " " + q.PlanID
		}
		checked, checkErr := s.verify(ctx, a.Username, password, source)
		if checkErr != nil {
			return out, checkErr
		}
		if checked != a {
			return out, Unauthorized
		}
	}
	s.mu.Lock()
	native := s.policy.Mode == "native"
	s.mu.Unlock()
	if !native || s.PowerOperation == nil {
		return power.Result{Code: "unavailable"}, nil
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	if q.Confirmed {
		if q.At != 0 {
			// 替换历史记录前，先将离线期间的阻断原因送入持久通知队列。
			if err = s.reconcilePower(ctx); err != nil {
				return out, err
			}
			if _, err = s.Observe(ctx, token, true); err != nil {
				return out, err
			}
		}
		if err = s.record(ctx, db, e, "pending"); err != nil {
			return out, err
		}
	}
	out = s.PowerOperation(ctx, f)
	if q.Confirmed {
		status := "failed"
		switch out.Code {
		case "scheduled", "cancelled", "conflict":
			status = "plan_" + out.Code
		case "accepted":
			status = "powerAccepted"
		case "unknown":
			status = "unknown"
		case "expired":
			status = "powerExpired"
		}
		if s.record(context.WithoutCancel(ctx), db, e, status) != nil {
			out.Code = "unknown"
		}
	}
	if out.Code == "status" {
		out.Last, err = s.lastPower(ctx, out)
		if err != nil {
			return power.Result{}, err
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return power.Result{}, err
	}
	return out, nil
}

// 只追踪最近的执行意图。断电可能发生在写入结果之前，保留待核实状态。
func (s *Service) lastPower(ctx context.Context, current power.Result) (*power.Last, error) {
	var last power.Last
	var target string
	err := s.db.QueryRowContext(ctx, `SELECT a.action,a.target,a.created_at,
 COALESCE((SELECT b.result FROM audit_events b WHERE b.id>a.id AND b.target=a.target AND b.action=a.action AND b.actor=a.actor ORDER BY b.id LIMIT 1),'unknown')
 FROM audit_events a WHERE a.action IN ('power_reboot','power_poweroff') AND a.result='pending' ORDER BY a.id DESC LIMIT 1`).Scan(&last.Action, &target, &last.At, &last.Result)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	last.Evidence = "unverified"
	fields := strings.Fields(target)
	if len(fields) == 3 && fields[0] == current.Host && len(current.Boot) == 64 {
		last.Evidence = "sameBoot"
		if fields[1] != current.Boot[:16] {
			last.Evidence = "newBoot"
		}
	}
	return &last, nil
}

func (s *Service) RunPowerNotifications(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		if err := s.reconcilePower(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("power notification unavailable")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Service) reconcilePower(ctx context.Context) error {
	r := s.PowerOperation(ctx, power.Frame{Admin: true, Owner: fmt.Sprintf("%x", sha256.Sum256([]byte("power:reconcile"))), Query: power.Request{Action: "status"}})
	if r.Code != "status" {
		return errors.New("power status unavailable")
	}
	p := r.Plan
	if p == nil || p.State == "pending" || p.State == "cancelled" {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var seen bool
	err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM audit_events WHERE action='powerDue' AND target=?)", p.ID).Scan(&seen)
	if err != nil || seen {
		return err
	}
	q := schema.New(tx)
	if err = s.record(ctx, q, event{"system", "powerDue", p.ID}, "plan_"+p.State); err != nil {
		return err
	}
	if p.State != "accepted" {
		a, err := readAlerts(ctx, q)
		if err != nil {
			return err
		}
		reason := map[string]string{"added": "新增活动业务", "unverified": "业务状态无法核实", "missed": "错过时间或主机已重启", "conflict": "外部计划冲突", "unknown": "执行结果未知", "failed": "主机请求失败"}[p.State]
		summary := fmt.Sprintf("电源计划 %s %s · %s，请核对主机状态", p.Action, time.Unix(p.At, 0).UTC().Format(time.RFC3339), reason)
		if err = s.enqueue(ctx, q, a.Policy, alert{level: "warning", text: summary}, s.now(), true); err != nil {
			return err
		}
	}
	return tx.Commit()
}
