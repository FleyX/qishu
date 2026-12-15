package auth

import (
	"context"
	"crypto/rand"

	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/disks"
)

type InitializationRequest struct {
	Change      disks.Initialization `json:"change"`
	Password    string               `json:"password"`
	ConfirmName string               `json:"confirmName"`
}

func (s *Service) Initialize(ctx context.Context, token, source string, m InitializationRequest) (out disks.InitReport, err error) {
	e := event{"?", "initializationRequest", "-"}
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

	if !q.Valid() {
		return out, Invalid
	}
	e.action = "previewInitialization"
	e.target = q.Name + " " + q.Target
	if q.Confirmed {
		e.action = "initializeDisk"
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
		return disks.InitReport{Code: "unavailable"}, nil
	}
	if err = s.record(ctx, db, e, "pending"); err != nil {
		return out, err
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	out = helper.Initialize(ctx, q, digest("initialization:"+token))
	if s.record(context.WithoutCancel(ctx), db, e, out.Code) != nil {
		return disks.InitReport{Code: "unknown"}, nil
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return disks.InitReport{}, err
	}
	return out, nil
}
