package auth

import (
	"context"
	"qishu/internal/config"
	"qishu/internal/database/schema"
	"slices"
)

type SettingsChange struct {
	Revision       string         `json:"revision"`
	Overwrite      string         `json:"overwrite"`
	Confirmed      bool           `json:"confirmed"`
	Policy         *config.Policy `json:"policy"`
	Restore        string         `json:"restore"`
	ConfirmVersion string         `json:"confirmVersion"`
	Password       string         `json:"password"`
}

func (s *Service) Settings(ctx context.Context, token string) (out config.Settings, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.adminTx(ctx, token, event{"?", "settings", "-"}, true, func(*schema.Queries) error {
		out, err = s.policy.Settings()
		return err
	})
	return
}

func (s *Service) SaveSettings(ctx context.Context, token, source string, m SettingsChange) (err error) {
	e := event{"?", "settings", "policy"}
	defer s.failed(ctx, &e, &err)
	a, err := s.account(ctx, schema.New(s.db), token)
	if err != nil {
		return err
	}
	e.actor = a.Username
	if a.Role != "admin" {
		return Forbidden
	}
	if m.Policy == nil || m.Revision == "" {
		return Invalid
	}
	if !m.Confirmed {
		return Confirmation
	}
	if m.Restore != "" {
		e.action = "restoreSettings"
		if m.ConfirmVersion != m.Restore || m.Password == "" {
			return Confirmation
		}
		checked, err := s.verify(ctx, a.Username, m.Password, source)
		if err != nil {
			return err
		}
		if checked != a {
			return Unauthorized
		}
	}
	// 与登录签发、限流及其他设置写入共用锁，先取锁再开事务。
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	current, err := s.account(ctx, q, token)
	if err != nil {
		return err
	}
	if current != a {
		return Unauthorized
	}
	snapshot, err := s.policy.Settings()
	if err != nil {
		return err
	}
	if !snapshot.Writable {
		return config.ReadOnly
	}
	expected := m.Revision
	if m.Overwrite != "" {
		if m.Restore != "" {
			return config.Conflict
		}
		expected = m.Overwrite
	}
	if expected != snapshot.Revision {
		return config.Conflict
	}
	if m.Restore != "" {
		if !slices.ContainsFunc(snapshot.History, func(v config.Version) bool {
			return v.ID == m.Restore && v.Policy == *m.Policy
		}) {
			return config.Conflict
		}
		e.target = m.Restore
	}
	return snapshot.Save(s.policy, *m.Policy, func(actual config.Config) error {
		if err := q.TightenSessions(ctx, limits(actual)); err != nil {
			return err
		}
		if err := q.Prune(ctx, s.now().UnixNano()); err != nil {
			return err
		}
		if err := s.record(ctx, q, e, "success"); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		s.policy = actual
		// 此后失败仅表示历史落盘或备份清理未核实，已提交的策略有独立成功记录。
		e.action = "settingsHistory"
		return nil
	})
}
