package auth

import (
	"context"
	"crypto/sha256"
	"fmt"
	"qishu/internal/database/schema"
	"qishu/internal/modules/services"
)

func (s *Service) Services(ctx context.Context, token, source, password, confirm string, q services.Request) (out services.Result, err error) {
	e := event{"?", "serviceRequest", "-"}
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
	f := services.Frame{Owner: fmt.Sprintf("%x", sha256.Sum256([]byte("services:"+token))), Admin: a.Role == "admin", Query: q}
	if q.Action != "list" {
		e.action = "service_" + q.Action
		e.target = q.Name
	}
	if q.Confirmed && services.Critical(q.Name) {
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
	if !native || s.ServiceOperation == nil {
		return services.Result{Code: "unavailable"}, nil
	}
	if q.Ticket != "" {
		if err = s.record(ctx, db, e, "pending"); err != nil {
			return out, err
		}
	}
	stops := &s.serviceStops
	stopping := q.Action == "stop" && q.Confirmed
	if stopping {
		// 等待并发停止操作后再复核会话。
		stops.mu.Lock()
		defer stops.mu.Unlock()
	}
	if _, err = s.Observe(ctx, token, f.Admin); err != nil {
		return out, err
	}
	out = s.ServiceOperation(ctx, f)
	if stopping {
		// 丢弃跨越停止操作的旧快照。
		stops.generation++
		if out.Code == "ok" && out.StopStamp != "" && out.StopStamp != "0" {
			if stops.stamps == nil {
				stops.stamps = make(map[string]string)
			}
			stops.stamps[q.Name] = out.StopStamp
		}
		out.StopStamp = ""
	}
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
		return services.Result{}, err
	}
	return out, nil
}
