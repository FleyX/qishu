package auth

import (
	"context"
	"crypto/rand"

	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/zfs"
)

type TransferRequest struct {
	zfs.Transfer
	Password    string `json:"password"`
	ConfirmName string `json:"confirmName"`
}

func (s *Service) TransferPool(ctx context.Context, token, source string, m TransferRequest) (out zfs.TransferReport, err error) {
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

	q := m.Transfer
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
	if q.Mode == "features" {
		e.action = "inspectFeatures"
	}
	if q.Mode == "upgrade" {
		e.action = "previewUpgrade"
	}
	if q.Mode == "upgrade" && q.Confirmed {
		e.action = "upgradePool"
	}
	if q.Mode == "destroy" {
		e.action = "previewPoolDestroy"
	}
	if q.Mode == "destroy" && q.Confirmed {
		e.action = "destroyPool"
	}
	if (q.Mode == "upgrade" || q.Mode == "destroy") && q.Confirmed {
		if m.ConfirmName != q.Name || m.Password == "" {
			return out, Confirmation
		}
		checked, err := s.verify(ctx, a.Username, m.Password, source)
		if err != nil {
			return out, err
		}
		if checked != a {
			return out, Unauthorized
		}
	} else if m.Password != "" || m.ConfirmName != "" {
		return out, Invalid
	}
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
