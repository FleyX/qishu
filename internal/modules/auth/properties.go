package auth

import (
	"context"
	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/zfs"
)

func (s *Service) Properties(ctx context.Context, token string, q zfs.Change) (out zfs.Report, err error) {
	e := event{"?", "datasetRequest", "-"}
	defer s.failed(ctx, &e, &err)
	db := schema.New(s.db)
	a, err := s.account(ctx, db, token)
	if err != nil {
		return out, err
	}
	e.actor = a.Username
	if q.Valid() {
		e.action = "dataset_" + q.Action
		e.target = q.Name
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
		return zfs.Report{Code: "unavailable"}, nil
	}
	if q.Confirmed {
		if err = s.record(ctx, db, e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	out = helper.Properties(ctx, q, digest("dataset:"+token))
	if q.Confirmed {
		result := "failed"
		if out.Code == "ok" {
			result = "success"
		} else if out.Code == "partial" {
			result = "partial"
		} else if out.Code == "unknown" {
			result = "unknown"
		}
		if s.record(context.WithoutCancel(ctx), db, e, result) != nil {
			out.Code = "unknown"
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return zfs.Report{}, err
	}
	return out, nil
}
