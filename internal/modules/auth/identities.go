package auth

import (
	"context"
	"crypto/sha256"
	"fmt"
	"qishu/internal/database/schema"

	"qishu/internal/modules/identities"
)

func (s *Service) Identities(ctx context.Context, token, source, password, confirm string, q identities.Request) (out identities.Result, err error) {
	e := event{"?", "identityRequest", "-"}
	defer s.failed(ctx, &e, &err)
	db := schema.New(s.db)
	a, err := s.account(ctx, db, token)
	if err != nil {
		return out, err
	}
	e.actor = a.Username
	if q.Action != "list" && a.Role != "admin" {
		return out, Forbidden
	}
	if !q.Valid() {
		return out, Invalid
	}
	f := identities.Frame{Owner: fmt.Sprintf("%x", sha256.Sum256([]byte("identities:"+token))), Admin: a.Role == "admin", Query: q}
	if q.Action != "list" {
		e.action = "identity_" + q.Action
		e.target = q.Name
	}
	if q.Ticket != "" {
		if confirm != q.Name || password == "" {
			return out, Confirmation
		}
		checked, checkErr := s.verify(ctx, a.Username, password, source)
		if checkErr != nil {
			return out, checkErr
		}
		if checked != a {
			return out, Unauthorized
		}
		f.Target = confirm
	} else if password != "" || confirm != "" {
		return out, Invalid
	}
	s.mu.Lock()
	native := s.policy.Mode == "native"
	s.mu.Unlock()
	if !native || s.IdentityOperation == nil {
		return identities.Result{Code: "unavailable"}, nil
	}
	if q.Ticket != "" {
		if err = s.record(ctx, db, e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, f.Admin); err != nil {
		return out, err
	}
	out = s.IdentityOperation(ctx, f)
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
		return identities.Result{}, err
	}
	return out, nil
}
