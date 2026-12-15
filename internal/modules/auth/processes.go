package auth

import (
	"context"
	"crypto/sha256"
	"fmt"
	"qishu/internal/database/schema"
	"qishu/internal/modules/processes"
)

func (s *Service) Processes(ctx context.Context, token, source, password, confirm string, q processes.Request) (out processes.Result, err error) {
	e := event{"?", "processRequest", "-"}
	defer s.failed(ctx, &e, &err)
	db := schema.New(s.db)
	a, err := s.account(ctx, db, token)
	if err != nil {
		return out, err
	}
	e.actor = a.Username
	if q.Action != "summary" && a.Role != "admin" {
		return out, Forbidden
	}
	if !q.Valid() {
		return out, Invalid
	}
	f := processes.Frame{Owner: fmt.Sprintf("%x", sha256.Sum256([]byte("processes:"+token))), Admin: a.Role == "admin", Query: q}
	if q.PID > 0 {
		e.action = "process_" + q.Action
		e.target = q.Label()
	}
	if q.Confirmed && q.Action == "force" {
		if confirm != q.Label() || password == "" {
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
	if !native || s.ProcessOperation == nil {
		return processes.Result{Code: "unavailable"}, nil
	}
	if q.Ticket != "" {
		if err = s.record(ctx, db, e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, f.Admin); err != nil {
		return out, err
	}
	out = s.ProcessOperation(ctx, f)
	if q.Action == "summary" {
		out.Ticket = ""
		for i := range out.Rows {
			out.Rows[i].Detail = nil
		}
	}
	if q.Ticket != "" {
		status := "failed"
		switch out.Code {
		case "ok":
			status = "success"
		case "running":
			status = "partial"
		case "unknown", "partial":
			status = out.Code
		}
		if s.record(context.WithoutCancel(ctx), db, e, status) != nil {
			out = processes.Result{Code: "unknown"}
		}
	}
	if _, err = s.Observe(ctx, token, f.Admin); err != nil {
		return processes.Result{}, err
	}
	return out, nil
}
