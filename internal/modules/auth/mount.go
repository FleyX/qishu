package auth

import (
	"context"
	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/disks"
)

func (s *Service) Mount(ctx context.Context, token string, q disks.MountRequest) (out disks.MountResult, err error) {
	e := event{"?", "mountRequest", "-"}
	defer s.failed(ctx, &e, &err)
	db := schema.New(s.db)
	a, err := s.account(ctx, db, token)
	if err != nil {
		return out, err
	}
	e.actor = a.Username
	if q.Valid() {
		e.action = "fs_" + q.Action
		e.target = q.Device + q.Path
	}
	if a.Role != "admin" {
		return out, Forbidden
	}
	if !q.Valid() {
		return out, Invalid
	}
	s.mu.Lock()
	native := s.policy.Mode == "native"
	s.mu.Unlock()
	if !native {
		return disks.MountResult{Code: "unavailable"}, nil
	}
	if q.Confirmed {
		if err = s.record(ctx, db, e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	out = helper.Mount(ctx, q)
	if q.Action == "list" && out.Code == "unavailable" {
		out = disks.Mount(ctx, q, false)
	}
	if q.Confirmed {
		result := "failed"
		if out.Code == "ok" {
			result = "success"
		} else if out.Code == "unknown" {
			result = "unknown"
		}
		if s.record(context.WithoutCancel(ctx), db, e, result) != nil {
			out.Code = "unknown"
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return disks.MountResult{}, err
	}
	return out, nil
}
