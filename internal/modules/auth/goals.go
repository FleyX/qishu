package auth

import (
	"context"
	"log/slog"
	"qishu/internal/config"
	"qishu/internal/database/schema"
	"qishu/internal/modules/tasks"
	"qishu/internal/modules/zfs"
	"strings"
)

type GoalChange struct {
	Dataset  string    `json:"dataset"`
	Identity string    `json:"identity"`
	Revision *int64    `json:"revision"`
	Hours    [3]*int64 `json:"hours"`
	Excluded *bool     `json:"excluded"`
}

type goalRecord struct {
	Goal      tasks.Goal
	EnabledAt [3]int64
	// 0 正常，1 已告警，2 已记录重复抑制。
	Incident [3]int
}

func (s *Service) ChangeGoal(ctx context.Context, token string, c GoalChange, pools zfs.Reader) error {
	if _, err := s.Observe(ctx, token, true); err != nil {
		s.Reject(ctx, token, err)
		return err
	}
	if c.Revision == nil || c.Excluded == nil || len(c.Identity) != 64 || c.Dataset == "" {
		return Invalid
	}
	for _, h := range c.Hours {
		if h == nil || *h < 0 || *h > 87600 {
			return Invalid
		}
	}
	points, inv, err := zfs.ProtectionPoints(ctx, pools, true)
	if err != nil || inv.Mode != "native" || !inv.Available {
		return tasks.ErrTarget
	}
	return s.saveGoal(ctx, token, c, points)
}

func (s *Service) saveGoal(ctx context.Context, token string, c GoalChange, points map[string]zfs.PointIdentity) error {
	target := "-"
	if id, ok := points[c.Dataset]; ok && !strings.Contains(c.Dataset, "@") && tasks.GoalIdentity(id) == c.Identity {
		target = c.Dataset
	}
	return s.adminTx(ctx, token, event{"?", "protection_goal", target}, true, func(q *schema.Queries) error {
		if target == "-" {
			return config.Conflict
		}
		a, err := readAlerts(ctx, q)
		if err != nil {
			return err
		}
		if a.Goals == nil {
			a.Goals = map[string]goalRecord{}
		}
		v := a.Goals[c.Identity]
		if v.Goal.Revision != *c.Revision {
			return config.Conflict
		}
		previous := v.Goal
		now := s.now().UnixMilli()
		v.Goal = tasks.Goal{Revision: *c.Revision + 1, Hours: [3]int64{*c.Hours[0], *c.Hours[1], *c.Hours[2]}, Excluded: *c.Excluded}
		for i, h := range v.Goal.Hours {
			if v.Goal.Excluded || h == 0 {
				v.Incident[i] = 0
				v.EnabledAt[i] = 0
			} else if previous.Excluded || previous.Hours[i] == 0 {
				v.EnabledAt[i] = now
			}
		}
		a.Goals[c.Identity] = v
		return a.save(ctx, q)
	})
}

func (s *Service) ProtectionOverview(ctx context.Context, inventory tasks.Reader, pools zfs.Reader) (tasks.Overview, error) {
	out, err := s.TaskArchive.Overview(ctx, inventory, pools, true, s.Protection)
	if err != nil {
		return out, err
	}
	a, err := readAlerts(ctx, schema.New(s.db))
	if err != nil {
		return out, err
	}
	now := s.now().UnixMilli()
	for _, r := range out.Rows {
		v := a.Goals[r.Identity]
		r.Evaluate(v.Goal, v.EnabledAt, now)
	}
	return out, nil
}

func (s *Service) ReconcileGoals(ctx context.Context, pools zfs.Reader) {
	if err := s.checkGoals(ctx, pools); err != nil && ctx.Err() == nil {
		slog.Error("protection evaluation unavailable")
	}
}

func (s *Service) checkGoals(ctx context.Context, pools zfs.Reader) error {
	a, err := readAlerts(ctx, schema.New(s.db))
	if err != nil || !a.Policy.Rules["protection"].Enabled {
		return err
	}
	for _, v := range a.Goals {
		if v.Goal.Excluded || v.Goal.Hours == [3]int64{} {
			continue
		}
		// 后台只取原生清单和身份凭据，不重复归档计划执行日志。
		out, err := (tasks.Archive{}).Overview(ctx, nil, pools, false, func(ctx context.Context) (tasks.ProtectionEvidence, error) {
			ev, e := s.Protection(ctx)
			ev.Plans = nil
			return ev, e
		})
		if err != nil {
			return err
		}
		return s.goalAlerts(ctx, out, a)
	}
	return nil
}

func (s *Service) goalAlerts(ctx context.Context, out tasks.Overview, before storedAlerts) error {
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
	rule := a.Policy.Rules["protection"]
	if !rule.Enabled || a.Policy.Revision != before.Policy.Revision {
		return nil
	}
	now := s.now()
	changed := false
	for _, r := range out.Rows {
		v, ok := a.Goals[r.Identity]
		if !ok || v.Goal.Revision != before.Goals[r.Identity].Goal.Revision {
			continue
		}
		r.Evaluate(v.Goal, v.EnabledAt, now.UnixMilli())
		for i, c := range r.Checks {
			prior := v.Incident[i]
			msg := alert{level: rule.Level, text: "保护目标 / protection " + r.Dataset + " " + c.Kind}
			switch {
			case c.State == "overdue" && prior < 2:
				v.Incident[i]++
				msg.text += " 超期 / overdue"
				if prior == 1 {
					msg.reason = "repeat"
				}
			case c.State == "met" && prior != 0:
				v.Incident[i] = 0
				msg.text += " 恢复 / recovered"
			default:
				continue
			}
			changed = true
			if c.State == "overdue" || a.Policy.Recovery {
				if err = s.enqueue(ctx, q, a.Policy, msg, now, native); err != nil {
					return err
				}
			}
		}
		a.Goals[r.Identity] = v
	}
	if !changed {
		return nil
	}
	if err = a.save(ctx, q); err != nil {
		return err
	}
	return tx.Commit()
}
