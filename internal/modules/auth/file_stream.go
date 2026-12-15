package auth

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"qishu/internal/database/schema"
	"qishu/internal/modules/directories"
	"strings"
	"time"
)

func (s *Service) Transfer(ctx context.Context, token string, q directories.Request, stream func(context.Context, directories.Frame, directories.BeginPublish) directories.Result) (directories.Result, error) {
	var out directories.Result
	a, err := s.Observe(ctx, token, true)
	if err != nil {
		return out, err
	}
	if !(q.Action == "upload" && q.Confirmed || q.Action == "download") || !q.Valid() || q.Proof != "" || q.DefaultIDs != "" {
		return out, Invalid
	}
	s.mu.Lock()
	private := filepath.Clean(s.policy.DataDir)
	native := s.policy.Mode == "native"
	s.mu.Unlock()
	if !native || strings.HasPrefix(q.Path+"/", private+"/") || strings.HasPrefix(private+"/", q.Path+"/") {
		return out, Forbidden
	}
	if s.FileTransfer == nil {
		return directories.Result{Code: "unavailable"}, nil
	}
	f := directories.Frame{Owner: fmt.Sprintf("%x", sha256.Sum256([]byte("directories:"+token))), Admin: true, Query: q}
	if err = s.bindFile(ctx, &f); err != nil {
		return out, err
	}
	check := func(ctx context.Context) error {
		if _, e := s.Observe(ctx, token, true); e != nil {
			return e
		}
		current := f
		if e := s.bindFile(ctx, &current); e != nil {
			return e
		}
		if current != f {
			return Forbidden
		}
		return nil
	}
	db := schema.New(s.db)
	e := event{a.Username, "directory_" + q.Action, fmt.Sprintf("%x", sha256.Sum256([]byte(q.FullPath()+"/"+q.Destination)))[:16]}
	if err = s.record(ctx, db, e, "pending"); err != nil {
		return out, err
	}
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-work.Done():
				done <- nil
				return
			case <-ticker.C:
				if x := check(ctx); x != nil {
					cancel()
					done <- x
					return
				}
			}
		}
	}()
	// 只将最后的发布与撤权串行化，传输和旧版复制期间仍可撤权。
	out = stream(work, f, func() func() {
		s.fileMu.Lock()
		verify, stop := context.WithTimeout(work, 5*time.Second)
		defer stop()
		if verify.Err() != nil || check(verify) != nil {
			s.fileMu.Unlock()
			return nil
		}
		return s.fileMu.Unlock
	})
	cancel()
	err = <-done
	if err == nil {
		err = check(ctx)
	}
	status := "failed"
	if err != nil || out.Code == "unknown" {
		status = "unknown"
	} else if out.Code == "ok" {
		status = "success"
	}
	audit, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	if s.record(audit, db, e, status) != nil {
		out.Code = "unknown"
	}
	return out, err
}
