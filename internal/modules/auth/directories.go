package auth

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"

	"qishu/internal/database/schema"
	"qishu/internal/modules/directories"
)

func (s *Service) Directories(ctx context.Context, token string, q directories.Request) (out directories.Result, err error) {
	e := event{"?", "directoryRequest", "-"}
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
	f := directories.Frame{Owner: fmt.Sprintf("%x", sha256.Sum256([]byte("directories:"+token))), Admin: a.Role == "admin", Query: q}
	e.action = "directory_" + q.Action
	e.target = fmt.Sprintf("%x", sha256.Sum256([]byte(q.Path)))[:16]
	s.mu.Lock()
	native := s.policy.Mode == "native"
	private := filepath.Clean(s.policy.DataDir)
	s.mu.Unlock()
	if strings.HasPrefix(q.Path+"/", private+"/") || strings.HasPrefix(private+"/", q.Path+"/") {
		return out, Forbidden
	}
	if !native || s.DirectoryOperation == nil {
		return directories.Result{Code: "unavailable"}, nil
	}
	if q.Ticket != "" {
		if err = s.record(ctx, db, e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, f.Admin); err != nil {
		return out, err
	}
	out = s.DirectoryOperation(ctx, f)
	if q.Ticket != "" {
		status := "failed"
		switch out.Code {
		case "ok":
			status = "success"
		case "unknown", "partial":
			status = out.Code
		}
		if s.record(context.WithoutCancel(ctx), db, e, status) != nil {
			out.Code = "unknown"
		}
	}
	if _, err = s.Observe(ctx, token, f.Admin); err != nil {
		return directories.Result{}, err
	}
	return out, nil
}
