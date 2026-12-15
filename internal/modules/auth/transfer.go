package auth

import (
	"context"
	"crypto/rand"

	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/zfs"
)

func (s *Service) TransferPool(ctx context.Context, token string, q zfs.Transfer) (out zfs.TransferReport, err error) {
	e := event{"?", "transferRequest", "-"}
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

	if !q.Valid() {
		return out, Invalid
	}
	e.action = "previewTransfer"
	if q.Mode == "scan" {
		e.action = "scanPools"
	} else if q.Confirmed {
		e.action = "transferPool"
	}
	e.target = q.Mode + " " + q.Name + " " + q.ID
	e.target += " " + rand.Text()
	s.mu.Lock()
	native := s.policy.Mode == "native"
	s.mu.Unlock()
	if !native {
		return zfs.TransferReport{Code: "unavailable"}, nil
	}
	if err = s.record(ctx, db, e, "pending"); err != nil {
		return out, err
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	out = helper.TransferPool(ctx, q, digest("transfer:"+token), s.poolApproval(token, a.ID))
	if s.record(context.WithoutCancel(ctx), db, e, out.Code) != nil {
		return zfs.TransferReport{Code: "unknown"}, nil
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return zfs.TransferReport{}, err
	}
	return out, nil
}
