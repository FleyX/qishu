package auth

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"time"

	"qishu/internal/database/schema"
	"qishu/internal/modules/directories"
)

type permissionJob struct {
	id     string
	report directories.Summary
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
}

func (j *permissionJob) save(ctx context.Context, db *schema.Queries, now time.Time, status string) error {
	b, err := json.Marshal(j.report)
	if err != nil {
		return err
	}
	progress := int64(100)
	if j.report.Changed > 0 {
		progress = int64(100 * (j.report.Changed - j.report.Remaining) / j.report.Changed)
	}
	count, err := db.UpdatePermissions(ctx, schema.UpdatePermissionsParams{ID: j.id, Status: status, Progress: progress, Result: string(b), UpdatedAt: now.UnixMilli()})
	if err == nil && count != 1 {
		return CannotCancel
	}
	return err
}

func (s *Service) startPermissions(ctx context.Context, token string, f directories.Frame, e event) directories.Result {
	st := &s.scans
	st.mu.Lock()
	if st.closed || st.permissions != nil {
		st.mu.Unlock()
		return directories.Result{Code: "unavailable"}
	}
	work, cancel := context.WithTimeout(context.Background(), time.Hour)
	j := &permissionJob{id: rand.Text(), ctx: work, cancel: cancel, done: make(chan struct{})}
	st.permissions = j
	st.mu.Unlock()
	release := func() {
		st.mu.Lock()
		defer st.mu.Unlock()
		j.cancel()
		st.permissions = nil
		close(j.done)
	}
	// 初次确认只建立工作清单和可选快照，不能在进度入库前改权。
	r := s.DirectoryOperation(ctx, f)
	if r.Code != "more" || r.Summary == nil {
		release()
		return r
	}
	f.Query.Step = true
	f.Query.Ticket = r.Ticket
	st.mu.Lock()
	j.report = *r.Summary
	st.mu.Unlock()
	b, err := json.Marshal(j.report)
	if err != nil || schema.New(s.db).StartPermissions(ctx, schema.StartPermissionsParams{ID: j.id, Result: string(b), UpdatedAt: s.now().UnixMilli()}) != nil {
		s.discardPermissions(f)
		release()
		return directories.Result{Code: "unknown", Summary: r.Summary}
	}
	st.revision.Add(1)
	go func() {
		defer release()
		s.runPermissions(j, token, f, e)
	}()
	return directories.Result{Code: "queued", Operation: j.id}
}

func (s *Service) runPermissions(j *permissionJob, token string, f directories.Frame, e event) {
	st := &s.scans
	db := schema.New(s.db)
	status := "running"
	for status == "running" {
		// 每次授权只允许一个对象，取消或会话失效时不再提交后续对象。
		var r directories.Result
		if _, err := s.Observe(j.ctx, token, true); err == nil && j.ctx.Err() == nil {
			r = s.DirectoryOperation(j.ctx, f)
		}
		st.mu.Lock()
		if r.Summary != nil {
			j.report = *r.Summary
		}
		switch r.Code {
		case "more":
			f.Query.Ticket = r.Ticket
		case "ok":
			status = "done"
		case "partial", "identity", "stale", "unavailable":
			status = "failed"
			j.report.Stop = r.Code
		case "":
			status = "failed"
			j.report.Stop = "authorization"
		default:
			status = "unknown"
			if r.Summary == nil && j.report.Remaining > 0 {
				j.report.Unknown++
				j.report.Remaining--
			}
			j.report.Stop = "unknown"
		}
		if j.ctx.Err() != nil && (r.Code == "" || r.Code == "more") {
			status = "cancelled"
			j.report.Stop = "cancelled"
			if st.closed || j.ctx.Err() == context.DeadlineExceeded {
				status = "interrupted"
				j.report.Stop = "interrupted"
			}
		}
		finish, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err := j.save(finish, db, s.now(), status); err != nil {
			status = "unknown"
			j.report.Stop = "unknown"
			_ = j.save(finish, db, s.now(), status)
		}
		if status != "running" {
			j.cancel()
			result := "failed"
			if status == "done" {
				result = "success"
			} else if status == "unknown" {
				result = "unknown"
			} else if j.report.Success > 0 || j.report.Failed > 0 {
				result = "partial"
			}
			_ = s.record(finish, db, e, result)
		}
		cancel()
		st.revision.Add(1)
		st.mu.Unlock()
	}

	if j.report.Remaining > 0 {
		s.discardPermissions(f)
	}
}

func (s *Service) discardPermissions(f directories.Frame) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	f.Query.Discard = true
	s.DirectoryOperation(ctx, f)
}
