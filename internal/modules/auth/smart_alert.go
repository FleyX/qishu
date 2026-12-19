package auth

import (
	"context"
	"log/slog"
	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/disks"
	"time"
)

type smartIncident struct {
	At               int64
	Active, Reported bool
}

// 只消费本次主动读取且经 Helper 复核的结果。清单和概览的历史值不参与告警。
func (s *Service) smartAlert(ctx context.Context, check disks.Check, out disks.Result, started int64) error {
	r := out.Reading
	if check.Test != "" || !check.Valid() || out.Code != "ok" || out.Sequence == "" || r == nil || r.At <= 0 || r.At < started || (r.State != "bad" && r.State != "good") {
		return nil
	}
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
	rule := a.Policy.Rules["smart"]
	now := s.now()
	prev := a.SMART[check.Fingerprint]
	if !rule.Enabled || r.At <= prev.At || r.At > now.UnixMilli() {
		return nil
	}

	// 恢复后仍保留时间，防止乱序完成的旧请求重新触发。
	next := smartIncident{At: r.At, Active: r.State == "bad"}
	v := alert{level: rule.Level, text: "SMART " + check.Name}
	send := false
	if next.Active {
		v.text += " 异常 / alert"
		next.Reported = prev.Active
		send = !prev.Reported
		if prev.Active {
			v.reason = "repeat"
		}
	} else if prev.Active && a.Policy.Recovery {
		v.text += " 恢复 / recovered"
		send = true
	}
	if send {
		if err = s.enqueue(ctx, q, a.Policy, v, now, native); err != nil {
			return err
		}
	}
	if a.SMART == nil {
		a.SMART = make(map[string]smartIncident)
	}
	a.SMART[check.Fingerprint] = next
	if err = a.save(ctx, q); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) SmartHistory(ctx context.Context, token string) (disks.TestHistory, error) {
	if _, err := s.Observe(ctx, token, true); err != nil {
		return disks.TestHistory{}, err
	}
	if !s.nativeDelivery() {
		return disks.TestHistory{}, Forbidden
	}
	h, err := helper.SmartHistory(ctx)
	if _, authErr := s.Observe(ctx, token, true); authErr != nil {
		return disks.TestHistory{}, authErr
	}
	return h, err
}

// 只读取主机保存的证据，面板离线期间的失败在恢复后补发。
func (s *Service) RunSmartAlerts(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		if s.nativeDelivery() {
			h, err := helper.SmartHistory(ctx)
			if err == nil {
				err = s.testAlerts(ctx, h)
			}
			if err != nil && ctx.Err() == nil {
				slog.Error("SMART history unavailable")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
func (s *Service) testAlerts(ctx context.Context, h disks.TestHistory) error {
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
	rule := a.Policy.Rules["smart"]
	if !rule.Enabled {
		return nil
	}
	if a.TestFailures == nil {
		a.TestFailures = map[string]bool{}
	}
	changed := false
	for _, r := range h.Items {
		if r.State != "startFailed" && r.State != "failed" || r.At < a.TestSince || len(r.Target) != 64 {
			continue
		}
		key := r.Timer + "/" + r.Run + "/" + r.Target
		if a.TestFailures[key] {
			continue
		}
		reason := "启动失败 / start failed"
		if r.State == "failed" {
			reason = "自检失败 / self-test failed"
		}
		v := alert{level: rule.Level, text: "SMART " + r.Device + "@" + r.Target[:12] + " " + reason}
		if err := s.enqueue(ctx, q, a.Policy, v, s.now(), native); err != nil {
			return err
		}
		a.TestFailures[key] = true
		changed = true
	}
	if !changed {
		return nil
	}
	if err = a.save(ctx, q); err != nil {
		return err
	}
	return tx.Commit()
}
