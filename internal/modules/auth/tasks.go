package auth

import (
	"context"
	"strings"

	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/tasks"
)

type TaskChange struct {
	Action      string      `json:"action"`
	Draft       tasks.Draft `json:"draft"`
	Version     string      `json:"version"`
	Confirmed   bool        `json:"confirmed"`
	ConfirmName string      `json:"confirmName"`
	Password    string      `json:"password"`
}

func (s *Service) TaskEditor(ctx context.Context, token, source string, m TaskChange) (out tasks.Result, err error) {
	q := tasks.Request{Action: m.Action, Draft: m.Draft, Version: m.Version, Confirmed: m.Confirmed}
	e := event{"?", "taskEditor", "-"}
	change := q.Action == "save" || q.Action == "import" || q.ControlChange()
	if q.Action == "import" {
		e.action = "importTask"
	} else if q.ControlChange() {
		e.action = "control_" + q.Action
	} else if q.Action == "save" {
		e.action = "saveTask"
		if q.Version != "" {
			e.action = "restoreTask"
		}
	}
	defer s.failed(ctx, &e, &err)
	a, err := s.account(ctx, schema.New(s.db), token)
	if err != nil {
		return out, err
	}
	e.actor = a.Username
	if tasks.ValidName.MatchString(q.Draft.Name) {
		e.target = q.Draft.Name
	}
	if a.Role != "admin" {
		return out, Forbidden
	}
	if change {
		if e.target == "-" || !q.Confirmed {
			return out, Invalid
		}
		if m.ConfirmName != "" || m.Password != "" || q.Draft.User == "root" || strings.HasPrefix(q.Version, "r") {
			if m.ConfirmName != e.target || m.Password == "" {
				return out, Confirmation
			}
			checked, err := s.verify(ctx, a.Username, m.Password, source)
			if err != nil {
				return out, err
			}
			if checked != a {
				return out, Unauthorized
			}
			q.AuthorizedTarget = e.target
		}
	}
	s.mu.Lock()
	native := s.policy.Mode == "native"
	s.mu.Unlock()
	if !native {
		return tasks.Result{Code: "unavailable"}, nil
	}
	if change {
		// 系统变更与 SQLite 无法共同提交，先持久化意图，断线后仍记录结果。
		if err = s.record(ctx, schema.New(s.db), e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	out = helper.Task(ctx, q)
	if change {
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
