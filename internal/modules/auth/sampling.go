package auth

import (
	"context"
	"database/sql"
	"qishu/internal/config"
	"qishu/internal/database/schema"
	"qishu/internal/modules/monitor"
)

type SamplingChange struct {
	Previous monitor.Policy `json:"previous"`
	Policy   monitor.Policy `json:"policy"`
}

func sampling(ctx context.Context, q *schema.Queries) (monitor.Policy, error) {
	row, err := q.Sampling(ctx)
	if err == sql.ErrNoRows {
		return monitor.DefaultPolicy(), nil
	}
	if err != nil {
		return monitor.Policy{}, err
	}
	p := monitor.DefaultPolicy()
	p.Active, p.Idle = row.ActiveSeconds, row.IdleSeconds
	h, err := q.HistoryPolicy(ctx)
	if err == nil {
		p.Days = h.RetentionDays
		p.Disabled = h.Disabled == 1
	} else if err != sql.ErrNoRows {
		return p, err
	}
	if !p.Valid() {
		return p, Invalid
	}
	return p, nil
}

func (s *Service) LoadSampling(ctx context.Context, live *monitor.Sampler) error {
	p, err := sampling(ctx, schema.New(s.db))
	if err == nil {
		live.Configure(p)
	}
	return err
}

func (s *Service) ChangeSampling(ctx context.Context, token string, live *monitor.Sampler, m SamplingChange) (err error) {
	e := event{"?", "sampling_change", "monitor"}
	defer s.failed(ctx, &e, &err)
	// 串行提交与生效，防止较早提交的策略最后覆盖新值。
	s.samplingMu.Lock()
	defer s.samplingMu.Unlock()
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
	if a.Role != "admin" {
		return Forbidden
	}
	if !m.Policy.Valid() || !m.Previous.Valid() {
		return Invalid
	}
	p, err := sampling(ctx, q)
	if err != nil {
		return err
	}
	if p != m.Previous {
		return config.Conflict
	}
	if err = q.SetSampling(ctx, schema.SetSamplingParams{ActiveSeconds: m.Policy.Active, IdleSeconds: m.Policy.Idle}); err != nil {
		return err
	}
	var disabled int64
	if m.Policy.Disabled {
		disabled = 1
	}
	if err = q.SetHistoryPolicy(ctx, schema.SetHistoryPolicyParams{RetentionDays: m.Policy.Days, Disabled: disabled}); err != nil {
		return err
	}
	if err = s.record(ctx, q, e, "success"); err != nil {
		return err
	}
	if err = q.Touch(ctx, schema.TouchParams{Digest: digest(token), LastSeen: s.now().UnixNano()}); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	live.Configure(m.Policy)
	return nil
}
