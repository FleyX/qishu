package auth

import (
	"context"
	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/tasks"
)

func (s *Service) TaskEditor(ctx context.Context, token string, q tasks.Request) (out tasks.Result, err error) {
	e := event{"?", "taskEditor", "-"}
	if q.Action == "save" {
		e.action = "saveTask"
	}
	defer s.failed(ctx, &e, &err)
	a, err := s.Observe(ctx, token, false)
	if err != nil {
		return out, err
	}
	e.actor = a.Username
	if a.Role != "admin" {
		return out, Forbidden
	}
	if tasks.ValidName.MatchString(q.Draft.Name) {
		e.target = q.Draft.Name
	}
	s.mu.Lock()
	native := s.policy.Mode == "native"
	s.mu.Unlock()
	if !native {
		return tasks.Result{Code: "unavailable"}, nil
	}
	if q.Action == "save" {
		if e.target == "-" || !q.Confirmed {
			return out, Invalid
		}
		// 系统变更与 SQLite 无法共同提交，先持久化意图，断线后仍记录结果。
		if err = s.record(ctx, schema.New(s.db), e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	out = helper.Task(ctx, q)
	if q.Action == "save" {
		result := "failed"
		if out.Code == "ok" {
			result = "success"
		} else if out.Code == "unknown" {
			result = "unknown"
		}
		if s.record(context.WithoutCancel(ctx), schema.New(s.db), e, result) != nil {
			out = tasks.Result{Code: "unknown"}
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return tasks.Result{}, err
	}
	return out, nil
}
