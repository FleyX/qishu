package auth

import (
	"context"
	"strings"

	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/tasks"
)

func (s *Service) ResetDrill(token string) {
	s.snapshotAction("drill:"+token, "", false)
}

func (s *Service) ResetSchedule(token string) {
	s.snapshotAction("schedule:"+token, "", false)
}

type TaskChange struct {
	Smart       *tasks.SmartPlan        `json:"smart"`
	Credential  *tasks.Credential       `json:"credential"`
	Schedule    *tasks.SnapshotSchedule `json:"schedule"`
	Replication *tasks.Replication      `json:"replication"`
	Pool        string                  `json:"pool"`
	Action      string                  `json:"action"`
	Draft       tasks.Draft             `json:"draft"`
	Version     string                  `json:"version"`
	Confirmed   bool                    `json:"confirmed"`
	ConfirmName string                  `json:"confirmName"`
	Password    string                  `json:"password"`
}

func (s *Service) TaskEditor(ctx context.Context, token, source string, m TaskChange) (out tasks.Result, err error) {
	q := tasks.Request{Smart: m.Smart, Credential: m.Credential, Schedule: m.Schedule, Replication: m.Replication, Pool: m.Pool, Action: m.Action, Draft: m.Draft, Version: m.Version, Confirmed: m.Confirmed}
	e := event{"?", "taskEditor", "-"}
	change := q.Action == "saveSmart" || q.Action == "saveSchedule" || q.ReplicaChange() || q.ScrubChange() || q.Action == "save" || q.Action == "import" || q.ControlChange()
	if q.IsReplica() {
		q.Owner = digest("replica:" + token)
		if strings.HasSuffix(q.Action, "Drill") {
			q.Owner = digest("drill:" + token)
		}
	}
	if q.IsSchedule() || q.ScrubChange() || q.ReplicaChange() {
		e.action = q.Action
	} else if q.Action == "import" {
		e.action = "importTask"
	} else if q.ControlChange() {
		e.action = "control_" + q.Action
	} else if q.Action == "saveSmart" {
		e.action = q.Action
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
	if q.IsCredential() {
		q.Owner = digest("credential:" + token)
		if !q.ValidCredential() || m.Password != "" || m.ConfirmName != "" {
			return out, Invalid
		}
		e.target = q.Credential.Name
		e.action = q.Action + "_" + q.Credential.Operation
	} else if q.Action == "listReplication" {
		if m.Password != "" || m.ConfirmName != "" || !q.ValidReplica() {
			return out, Invalid
		}
		e.action = q.Action
	} else if q.Action == "cancelDrill" {
		e.action = q.Action
	} else if q.IsReplica() {
		if q.Schedule != nil || q.Replication == nil || !q.Replication.Valid() {
			return out, Invalid
		}
		e.target = q.Replication.Target
		if q.Action == "previewDrill" || q.Action == "reviewDrill" || q.Action == "previewReplication" || q.Action == "reviewReplication" {
			e.action = q.Action
		}
	} else if q.ScrubChange() && tasks.ValidPool(q.Pool) {
		e.target = q.Pool
	} else if !q.ScrubChange() && tasks.ValidName.MatchString(q.Draft.Name) {
		e.target = q.Draft.Name
	}
	if a.Role != "admin" {
		return out, Forbidden
	}
	// 先在 Web 端消费，取消时即使 Helper 正忙也不保留可提交的旧授权。
	switch q.Action {
	case "previewDrill", "reviewDrill", "cancelDrill":
		s.ResetDrill(token)
	case "runDrill", "scheduleDrill":
		if !s.snapshotAction("drill:"+token, q.Draft.Revision, false) || q.Draft.Revision == "" {
			return out, Confirmation
		}
	}
	if q.IsSchedule() {
		q.Owner = digest("schedule:" + token)
		if !s.snapshotAction("schedule:"+token, q.Version, false) || q.Action == "saveSchedule" && q.Version == "" {
			return out, Confirmation
		}
	}
	if change {
		if e.target == "-" || !q.Confirmed {
			return out, Invalid
		}
		if q.Action == "saveSmart" || q.Action == "scheduleDrill" || q.Action == "scheduleReplication" || q.Action == "saveSchedule" || q.Action == "scheduleScrub" || m.ConfirmName != "" || m.Password != "" || q.Draft.User == "root" || strings.HasPrefix(q.Version, "r") {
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
	if q.IsReplica() {
		if !q.ValidReplica() {
			return out, Invalid
		}
		if q.Replication != nil {
			e.target = q.Replication.Source + " → " + q.Replication.Target
			if q.Replication.Peer != "" {
				e.target = q.Replication.Direction + " " + q.Replication.Peer + " " + e.target
			}
		}
	}
	if change || q.IsCredential() || q.IsSchedule() || q.IsReplica() {
		// 系统变更与 SQLite 无法共同提交，先持久化意图，断线后仍记录结果。
		if err = s.record(ctx, schema.New(s.db), e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	out = helper.Task(ctx, q)
	if change || q.IsCredential() || q.IsSchedule() || q.IsReplica() {
		result := "failed"
		if out.Code == "ok" {
			result = "success"
			if out.ReplicaBlocked {
				result = "unknown"
			}
			if q.Action == "runDrill" || q.Action == "runReplication" {
				result = "repQueued"
			}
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
	if q.Action == "previewDrill" && out.Code == "ok" && out.Draft.Revision != "" {
		s.snapshotAction("drill:"+token, out.Draft.Revision, true)
	}
	if q.IsSchedule() && out.Schedule != nil && out.Schedule.Ticket != "" {
		s.snapshotAction("schedule:"+token, out.Schedule.Ticket, true)
	}
	return out, nil
}
