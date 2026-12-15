package auth

import (
	"context"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"qishu/internal/database/schema"
)

type Notification struct {
	ID        int64  `json:"id"`
	CreatedAt int64  `json:"createdAt"`
	Content   string `json:"content"`
	Read      bool   `json:"read"`
}
type Inbox struct {
	Unread int64          `json:"unread"`
	Items  []Notification `json:"items"`
}
type Delivery struct {
	Summary     string `json:"summary,omitempty"`
	Suppression string `json:"suppression,omitempty"`
	Instance    int64  `json:"instance,omitempty"`
	Test        bool   `json:"test,omitempty"`
	ID          int64  `json:"id"`
	CreatedAt   int64  `json:"createdAt"`
	Channel     string `json:"channel"`
	Result      string `json:"result"`
	Reason      string `json:"reason"`
}

// Notify 只接收业务模块生成的安全摘要。仅非敏感状态允许显式指定 all。
func (s *Service) Notify(ctx context.Context, audience, content string) error {
	if (audience != "admin" && audience != "all") || strings.TrimSpace(content) == "" || len(content) > 4096 {
		return Invalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = distribute(ctx, schema.New(tx), s.now().UnixMilli(), audience, content); err != nil {
		return err
	}
	return tx.Commit()
}
func distribute(ctx context.Context, q *schema.Queries, at int64, audience, content string) error {
	id, err := q.AddNotification(ctx, schema.AddNotificationParams{CreatedAt: at, Audience: audience, Content: content})
	if err != nil {
		return err
	}
	n, err := q.DistributeNotification(ctx, id)
	if err != nil {
		return err
	}
	if n == 0 {
		return Missing
	}
	if err = q.AddDelivery(ctx, schema.AddDeliveryParams{CreatedAt: at, Channel: "inbox", Result: "success"}); err != nil {
		return err
	}
	return nil
}

// RecordDelivery 不保留外部响应、地址或异常原文。
func (s *Service) RecordDelivery(ctx context.Context, channel, result, reason string) error {
	switch channel {
	case "smtp", "webhook", "wecom", "dingtalk", "feishu", "telegram", "bark":
	default:
		return Invalid
	}
	switch result {
	case "failed":
		if reason != "timeout" && reason != "rejected" {
			reason = "unavailable"
		}
	case "success", "suppressed":
		reason = ""
	default:
		return Invalid
	}
	return schema.New(s.db).AddDelivery(ctx, schema.AddDeliveryParams{CreatedAt: s.now().UnixMilli(), Channel: channel, Result: result, Reason: reason})
}

func (s *Service) notificationCutoff() int64 {
	return s.now().Add(-time.Duration(s.notificationDays) * 24 * time.Hour).UnixMilli()
}
func pageEnd(before int64) int64 {
	if before == 0 {
		return math.MaxInt64
	}
	return before
}

func (s *Service) Inbox(ctx context.Context, token string, before int64) (Inbox, error) {
	out := Inbox{Items: []Notification{}}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	a, err := s.account(ctx, q, token)
	if err != nil {
		return out, err
	}
	cutoff := s.notificationCutoff()
	out.Unread, err = q.CountUnread(ctx, schema.CountUnreadParams{AccountID: a.ID, CreatedAt: cutoff, Role: a.Role})
	if err != nil {
		return out, err
	}
	rows, err := q.ListInbox(ctx, schema.ListInboxParams{AccountID: a.ID, CreatedAt: cutoff, ID: pageEnd(before), Role: a.Role})
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		out.Items = append(out.Items, Notification{r.ID, r.CreatedAt, r.Content, r.Seen != 0})
	}
	return out, tx.Commit()
}
func (s *Service) Deliveries(ctx context.Context, token string, before int64) ([]Delivery, error) {
	out := []Delivery{}
	err := s.adminTx(ctx, token, event{"?", "deliveries", "-"}, false, func(q *schema.Queries) error {
		rows, err := q.ListDeliveries(ctx, schema.ListDeliveriesParams{CreatedAt: s.notificationCutoff(), ID: pageEnd(before)})
		for _, r := range rows {
			if r.Phase != "" {
				r.Result = r.Phase
			}
			out = append(out, Delivery{r.Summary, r.Suppression, r.Instance, r.Trial != 0, r.ID, r.CreatedAt, r.Channel, r.Result, r.Reason})
		}
		return err
	})
	return out, err
}
func (s *Service) MarkRead(ctx context.Context, token string, id int64) (err error) {
	e := event{"?", "notification_read", "-"}
	defer s.failed(ctx, &e, &err)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	a, err := s.account(ctx, q, token)
	if err != nil {
		return err
	}
	e.actor = a.Username
	if id < 1 {
		return Invalid
	}
	e.target = strconv.FormatInt(id, 10)
	n, err := q.MarkRead(ctx, schema.MarkReadParams{AccountID: a.ID, NotificationID: id, CreatedAt: s.notificationCutoff(), Role: a.Role})
	if err != nil {
		return err
	}
	if n == 0 {
		return Missing
	}
	if err = s.record(ctx, q, e, "success"); err != nil {
		return err
	}
	if err = q.Touch(ctx, schema.TouchParams{Digest: digest(token), LastSeen: s.now().UnixNano()}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) pruneNotifications(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	cutoff := s.notificationCutoff()
	if err = q.PruneNotifications(ctx, cutoff); err != nil {
		return err
	}
	if err = q.PruneDeliveries(ctx, cutoff); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) RunNotificationCleanup(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if err := s.pruneNotifications(ctx); err != nil && ctx.Err() == nil {
			slog.Error("notification cleanup failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
