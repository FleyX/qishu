package auth

import (
	"context"
	"crypto/sha256"
	"fmt"
	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/remotes"
)

func (s *Service) Remote(ctx context.Context, token, source, password, confirm string, q remotes.Request) (out remotes.Result, err error) {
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
	if q.AuthorizedTarget != "" {
		return out, Invalid
	}
	if q.Action == "transfer" && q.Confirmed {
		if confirm != q.Target() || password == "" {
			return out, Confirmation
		}
		checked, err := s.verify(ctx, a.Username, password, source)
		if err != nil {
			return out, err
		}
		if checked != a {
			return out, Unauthorized
		}
		q.AuthorizedTarget = confirm
	} else if password != "" || confirm != "" {
		return out, Invalid
	}
	if !q.Valid() {
		return out, Invalid
	}
	if q.Action == "transfer" {
		e.action = "remote_" + q.Direction + "_" + q.Mode
		e.target = q.Name
		if q.Task != "" {
			e.target += "/" + q.Task
		} else if q.Confirmed {
			e.target += "/qishu-cloud-" + q.Ticket[:24] + ".service"
		}
	}
	s.mu.Lock()
	native := s.policy.Mode == "native"
	s.mu.Unlock()
	if !native {
		return remotes.Result{Code: "unavailable"}, nil
	}
	if q.Confirmed || q.Action == "test" {
		if err = s.record(ctx, db, e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	out = helper.Remote(ctx, q, fmt.Sprintf("%x", sha256.Sum256([]byte("remote:"+token))))
	if q.Confirmed || q.Action == "test" {
		result := "failed"
		if out.Code == "ok" {
			result = "success"
			if q.Action == "transfer" {
				result = "cloudQueued"
				if q.Task != "" {
					result = "cloudScheduled"
				}
			}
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
