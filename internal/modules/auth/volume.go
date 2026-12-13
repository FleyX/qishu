package auth

import (
	"context"
	"crypto/sha256"
	"fmt"
	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/zfs"
)

func (s *Service) Volume(ctx context.Context, token string, q zfs.VolumeRequest) (out zfs.VolumeResult, err error) {
	e := event{"?", "volumeRequest", "-"}
	defer s.failed(ctx, &e, &err)
	db := schema.New(s.db)
	a, err := s.account(ctx, db, token)
	if err != nil {
		return out, err
	}
	e.actor = a.Username
	if q.Valid() {
		e.action = "zvol_" + q.Action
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
		return zfs.VolumeResult{Code: "unavailable"}, nil
	}
	if q.Confirmed {
		if err = s.record(ctx, db, e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	out = helper.Volume(ctx, q, fmt.Sprintf("%x", sha256.Sum256([]byte("volume:"+token))))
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
		return zfs.VolumeResult{}, err
	}
	return out, nil
}
