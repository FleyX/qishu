package auth

import (
	"context"
	"errors"
	"qishu/internal/database/schema"
	"qishu/internal/modules/journal"
)

var JournalUnavailable = errors.New("journal unavailable")
var JournalFailed = errors.New("journal failed")

// 只审计固定动作和目标。发送回调逐段复核，客户端断开也要记录失败。
func (s *Service) QueryJournal(ctx context.Context, token string, f journal.Filter, export bool, send func(journal.Result) error) (err error) {
	e := event{"?", "journalRead", "journald"}
	if export {
		e.action = "journalExport"
	}
	defer s.failed(ctx, &e, &err)
	user, err := s.Observe(ctx, token, false)
	if err != nil {
		return err
	}
	e.actor = user.Username
	if user.Role != "admin" {
		return Forbidden
	}
	if !f.Valid() {
		return Invalid
	}
	q := schema.New(s.db)
	if err = s.record(ctx, q, e, "pending"); err != nil {
		return err
	}
	if s.Journal == nil {
		return JournalUnavailable
	}
	out, readErr := s.Journal(ctx, f)
	if _, err = s.Observe(ctx, token, true); err != nil {
		return err
	}
	if readErr != nil {
		return JournalFailed
	}
	if out.Entries == nil {
		return JournalUnavailable
	}
	if err = send(out); err != nil {
		return err
	}
	result := "success"
	if out.Truncated {
		result = "journalPartial"
	}
	return s.record(ctx, q, e, result)
}
