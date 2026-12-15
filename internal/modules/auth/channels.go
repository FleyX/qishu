package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"qishu/internal/database/schema"
)

type Channel struct {
	ID      int64  `json:"id"`
	Kind    string `json:"kind"`
	Enabled bool   `json:"enabled"`
}
type ChannelChange struct {
	Action    string `json:"action"`
	ID        int64  `json:"id"`
	Confirmed bool   `json:"confirmed"`
	ChannelConfig
}
type ChannelResult struct {
	ID     int64  `json:"id"`
	Result string `json:"result"`
	Reason string `json:"reason"`
}

func (s *Service) Channels(ctx context.Context, token string) ([]Channel, error) {
	out := []Channel{}
	err := s.adminTx(ctx, token, event{"?", "channels", "-"}, false, func(q *schema.Queries) error {
		rows, err := q.Channels(ctx)
		for _, r := range rows {
			out = append(out, Channel{r.ID, r.Kind, r.Enabled != 0})
		}
		return err
	})
	return out, err
}

func (s *Service) ChangeChannel(ctx context.Context, token string, m ChannelChange) (out ChannelResult, err error) {
	e := event{"?", "channels", "-"}
	defer s.failed(ctx, &e, &err)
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
	e.actor = a.Username
	if a.Role != "admin" {
		return out, Forbidden
	}
	var row schema.Channel
	switch m.Action {
	case "create":
		if m.ID != 0 || !s.sender.valid(m.ChannelConfig) {
			return out, Invalid
		}
		cfg, _ := json.Marshal(m.ChannelConfig)
		m.ID, err = q.CreateChannel(ctx, schema.CreateChannelParams{Kind: m.Kind, Config: string(cfg)})
	case "test", "enable", "disable", "delete":
		if m.ID < 1 || m.ChannelConfig != (ChannelConfig{}) {
			return out, Invalid
		}
		e.target = strconv.FormatInt(m.ID, 10)
		row, err = q.Channel(ctx, m.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return out, Missing
		}
		if err != nil {
			return out, err
		}
		if !m.Confirmed {
			return out, Confirmation
		}
		switch m.Action {
		case "delete":
			err = q.DeleteChannel(ctx, m.ID)
		case "enable", "disable":
			var enabled int64
			if m.Action == "enable" {
				enabled = 1
			}
			err = q.EnableChannel(ctx, schema.EnableChannelParams{ID: m.ID, Enabled: enabled})
		}
	default:
		return out, Invalid
	}
	if err != nil {
		return out, err
	}
	if m.Action == "disable" || m.Action == "delete" {
		if err = q.CancelPendingAlerts(ctx, m.ID); err != nil {
			return out, err
		}
	}
	e.target = strconv.FormatInt(m.ID, 10)
	e.action = "channel_" + m.Action
	if err = q.Touch(ctx, schema.TouchParams{Digest: digest(token), LastSeen: s.now().UnixNano()}); err != nil {
		return out, err
	}
	// 先持久化发起证据，网络操作不可随数据库回滚。
	if err = s.record(ctx, q, e, "success"); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	if m.Action != "test" {
		return ChannelResult{m.ID, "success", ""}, nil
	}
	e.action = "channel_result"
	out, err = s.deliver(ctx, row, "Qishu test", &e)
	if err != nil {
		return out, err
	}
	e.action = "channels"
	_, err = s.Observe(ctx, token, true)
	return out, err
}

// SendEnabled 仅供业务模块分发可对外公开的摘要，逐个复核实例，独立记录结果。
func (s *Service) SendEnabled(ctx context.Context, summary string) ([]ChannelResult, error) {
	if len(summary) == 0 || len(summary) > 4096 {
		return nil, Invalid
	}
	q := schema.New(s.db)
	rows, err := q.Channels(ctx)
	if err != nil {
		return nil, err
	}
	var results []ChannelResult
	var failures []error
	for _, r := range rows {
		if r.Enabled == 0 {
			continue
		}
		row, err := q.Channel(ctx, r.ID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if row.Enabled == 0 {
			continue
		}
		result, err := s.deliver(ctx, row, summary, nil)
		results = append(results, result)
		if err != nil {
			failures = append(failures, err)
		}
	}
	return results, errors.Join(failures...)
}

func (s *Service) deliver(ctx context.Context, row schema.Channel, summary string, e *event) (ChannelResult, error) {
	out := s.sendChannel(ctx, row, summary)
	// 客户端断开也要尽力记录已发生的投递。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	if err = q.AddDelivery(ctx, schema.AddDeliveryParams{CreatedAt: s.now().UnixMilli(), Channel: row.Kind, Result: out.Result, Reason: out.Reason}); err != nil {
		return out, err
	}
	link := schema.AddInstanceDeliveryParams{Instance: row.ID}
	if e != nil {
		link.Trial = 1
	}
	if err = q.AddInstanceDelivery(ctx, link); err != nil {
		return out, err
	}
	if e != nil {
		if err = s.record(ctx, q, *e, out.Result); err != nil {
			return out, err
		}
	}
	return out, tx.Commit()
}

func (s *Service) sendChannel(ctx context.Context, row schema.Channel, summary string) ChannelResult {
	var cfg ChannelConfig
	out := ChannelResult{row.ID, "failed", "unavailable"}
	if !s.nativeDelivery() {
		out.Result = "suppressed"
	} else if json.Unmarshal([]byte(row.Config), &cfg) == nil && cfg.Kind == row.Kind && s.sender.valid(cfg) {
		out.Reason = s.sender.send(ctx, cfg, summary)
		if out.Reason == "" {
			out.Result = "success"
		}
	}
	return out
}
func (s *Service) nativeDelivery() bool {
	// 设置更新会替换整个策略，读取模式后释放锁，避免网络等待阻塞会话。
	s.mu.Lock()
	native := s.policy.Mode == "native"
	s.mu.Unlock()
	return native
}
