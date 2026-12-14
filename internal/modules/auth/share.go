package auth

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/shares"
	"strings"
)

func (s *Service) Share(ctx context.Context, token, source, password string, q shares.Request) (out shares.Result, err error) {
	e := event{"?", "shareRequest", "-"}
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
	if q.Confirmed && (!q.Valid() || password == "") {
		return out, Confirmation
	}
	if !q.Valid() || !q.Confirmed && password != "" {
		return out, Invalid
	}
	if q.Confirmed {
		e.action = "shareOnboard"
		e.target = q.ConfirmTarget
		if q.Share != nil || q.Export != nil || q.Version != "" {
			e.action = q.Action
			e.target = fmt.Sprintf("%x", sha256.Sum256([]byte(q.ConfirmTarget)))[:16]
		}
		checked, err := s.verify(ctx, a.Username, password, source)
		if err != nil {
			return out, err
		}
		if checked != a {
			return out, Unauthorized
		}
	}
	s.mu.Lock()
	native := s.policy.Mode == "native"
	private := filepath.Clean(s.policy.DataDir)
	s.mu.Unlock()
	if q.Share != nil || q.Export != nil {
		var path string
		if q.Share != nil {
			path = q.Share.Value.Path
		} else {
			path = q.Export.Path
		}
		if private == "/" || strings.HasPrefix(path+"/", private+"/") || strings.HasPrefix(private+"/", path+"/") {
			return out, Forbidden
		}
	}
	if !native {
		return shares.Result{Code: "unavailable"}, nil
	}
	if q.Confirmed {
		if err = s.record(ctx, db, e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	out = helper.Share(ctx, q, private, fmt.Sprintf("%x", sha256.Sum256([]byte("share:"+token))))
	if q.Confirmed {
		result := "failed"
		if out.Code == "ok" {
			result = "success"
		} else if out.Code == "restored" {
			result = "restored"
		} else if out.Code == "unknown" {
			result = "unknown"
		}
		if s.record(context.WithoutCancel(ctx), db, e, result) != nil {
			out.Code = "unknown"
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return shares.Result{}, err
	}
	return out, nil
}
