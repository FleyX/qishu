package auth

import (
	"context"
	"crypto/rand"

	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/zfs"
)

type KeyChangeRequest struct {
	Change      zfs.KeyChange `json:"change"`
	Passphrase  string        `json:"passphrase"`
	Password    string        `json:"password"`
	ConfirmName string        `json:"confirmName"`
}

func (s *Service) ManageKeys(ctx context.Context, token, source string, m KeyChangeRequest) (out zfs.KeyReport, err error) {
	e := event{"?", "keyChangeRequest", "-"}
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
	q := m.Change

	if !q.Valid(m.Passphrase) {
		return out, Invalid
	}
	e.action = "previewKeyChange"
	e.target = q.Mode + " " + q.Name
	if q.Mode == "status" {
		e.action = "keyStatus"
	}
	if q.Confirmed {
		e.action = "manageKeys"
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
		return zfs.KeyReport{Code: "unavailable"}, nil
	}
	if err = s.record(ctx, db, e, "pending"); err != nil {
		return out, err
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	out = helper.ManageKeys(ctx, q, digest("keyChange:"+token), m.Passphrase, s.poolApproval(token, a.ID))
	if s.record(context.WithoutCancel(ctx), db, e, out.Code) != nil {
		return zfs.KeyReport{Code: "unknown"}, nil
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return zfs.KeyReport{}, err
	}
	return out, nil
}
