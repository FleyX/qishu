package auth

import (
	"context"
	"qishu/internal/database/schema"
	"qishu/internal/modules/disks"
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
