package auth

import (
	"context"
	"crypto/sha256"
	"fmt"
	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/remotes"
)

func (s *Service) Remote(ctx context.Context, token string, q remotes.Request) (out remotes.Result, err error) {
	e := event{"?", "remoteRequest", "-"}
	defer s.failed(ctx, &e, &err)
	db := schema.New(s.db)
	a, err := s.account(ctx, db, token)
	if err != nil {
		return out, err
	}
	e.actor = a.Username
	if q.Valid() && q.Action != "list" {
		e.action = "remote_" + q.Action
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
		return remotes.Result{Code: "unavailable"}, nil
	}
	if q.Confirmed {
		if err = s.record(ctx, db, e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	out = helper.Remote(ctx, q, fmt.Sprintf("%x", sha256.Sum256([]byte("remote:"+token))))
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
		return remotes.Result{}, err
	}
	return out, nil
}
