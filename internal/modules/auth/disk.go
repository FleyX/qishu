package auth

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/disks"
)

func (s *Service) DiskCheck(ctx context.Context, token string, q disks.Check) (out disks.Result, err error) {
	e := event{"?", "diskPreview", "-"}
	if q.Confirmed || q.Test == "" {
		e.action = "diskCheck"
		switch q.Test {
		case "short":
			e.action = "diskShort"
		case "long":
			e.action = "diskLong"
		}
	}
	defer s.failed(ctx, &e, &err)
	a, err := s.account(ctx, schema.New(s.db), token)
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
	e.target = q.Name + "@" + q.Fingerprint
	s.mu.Lock()
	native := s.policy.Mode == "native"
	s.mu.Unlock()
	if !native {
		return disks.Result{Code: "unavailable"}, nil
	}
	if q.Confirmed || q.Test == "" {
		if err = s.record(ctx, schema.New(s.db), e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	started := s.now().UnixMilli()
	out = helper.Disk(ctx, q, fmt.Sprintf("%x", sha256.Sum256([]byte("disk:"+token))))
	if q.Confirmed || q.Test == "" {
		result := "failed"
		switch out.Code {
		case "ok", "started":
			result = "success"
		case "unknown":
			result = "unknown"
		}
		if s.record(context.WithoutCancel(ctx), schema.New(s.db), e, result) != nil {
			out = disks.Result{Code: "unknown"}
		} else if err := s.smartAlert(context.WithoutCancel(ctx), q, out, started); err != nil {
			slog.Error("SMART alert evaluation failed")
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return disks.Result{}, err
	}
	return out, nil
}
