package auth

import (
	"context"
	"database/sql"
	"qishu/internal/config"
	"qishu/internal/database/schema"
	"slices"
)

type SettingsChange struct {
	Access         *config.Access `json:"access"`
	ConfirmListen  string         `json:"confirmListen"`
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
	err = s.adminTx(ctx, token, event{"?", "settings", "-"}, false, func(*schema.Queries) error {
		out, err = s.policy.Settings()
		if s.trial != nil {
			out.Writable = false
			out.Pending = s.trial.status()
		}
		return err
	})
	return
}

func (s *Service) SaveSettings(ctx context.Context, token, source string, m SettingsChange) (pending *config.Pending, err error) {
	e := event{"?", "settings", "policy"}
	if m.Access != nil {
		e.action = "testAccess"
		e.target = "access"
	}
	defer s.failed(ctx, &e, &err)
	a, err := s.account(ctx, schema.New(s.db), token)
	if err != nil {
		return nil, err
	}
	e.actor = a.Username
	if a.Role != "admin" {
		return nil, Forbidden
	}
	if m.Policy == nil || m.Revision == "" {
		return nil, Invalid
	}
	if !m.Confirmed {
		return nil, Confirmation
	}
	if m.Restore != "" || m.Access != nil {
		if m.Restore != "" {
			e.action = "restoreSettings"
			if m.ConfirmVersion != m.Restore || m.Password == "" {
				return nil, Confirmation
			}
		} else if m.ConfirmListen != m.Access.Listen || m.Password == "" {
			return nil, Confirmation
		}
		checked, err := s.verify(ctx, a.Username, m.Password, source)
		if err != nil {
			return nil, err
		}
		if checked != a {
			return nil, Unauthorized
		}
	}
	// 与登录签发、限流及其他设置写入共用锁，先取锁再开事务。
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.trial != nil {
		return nil, config.Conflict
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	current, err := s.account(ctx, q, token)
	if err != nil {
		return nil, err
	}
	if current != a {
		return nil, Unauthorized
	}
	snapshot, err := s.policy.Settings()
	if err != nil {
		return nil, err
	}
	if !snapshot.Writable {
		return nil, config.ReadOnly
	}
	expected := m.Revision
	if m.Overwrite != "" {
		if m.Restore != "" {
			return nil, config.Conflict
		}
		expected = m.Overwrite
	}
	if expected != snapshot.Revision {
		return nil, config.Conflict
	}
	if m.Restore != "" {
		if !slices.ContainsFunc(snapshot.History, func(v config.Version) bool {
			if v.ID != m.Restore || v.Policy != *m.Policy {
				return false
			}
			if v.Access.Equal(snapshot.Access) {
				return m.Access == nil || m.Access.Equal(v.Access)
			}
			return v.Access.Equal(m.Access)
		}) {
			return nil, config.Conflict
		}
		e.target = m.Restore
	}
	if m.Access != nil && !m.Access.Equal(snapshot.Access) {
		if m.Restore != "" {
			e.action = "testRestore"
		}
		err = s.startTrial(ctx, tx, snapshot, m, e)
		if err != nil {
			return nil, err
		}
		return s.trial.status(), nil
	}
	return nil, s.persist(ctx, tx, snapshot, s.policy, *m.Policy, &e)
}

func (s *Service) persist(ctx context.Context, tx *sql.Tx, snapshot config.Settings, c config.Config, p config.Policy, e *event) error {
	q := schema.New(tx)
	return snapshot.Save(c, p, func(actual config.Config) error {
		if err := q.TightenSessions(ctx, limits(actual)); err != nil {
			return err
		}
		if err := q.Prune(ctx, s.now().UnixNano()); err != nil {
			return err
		}
		if err := s.record(ctx, q, *e, "success"); err != nil {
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

// 独立列出允许迁移的字段，避免源配置扩展时自动带出敏感信息。
type SettingsExport struct {
	Version int `json:"version"`
	Policy  struct {
		IdleSeconds     int `json:"idleSeconds"`
		LifetimeSeconds int `json:"lifetimeSeconds"`
		FailureLimit    int `json:"failureLimit"`
		HistoryLimit    int `json:"historyLimit"`
	} `json:"policy"`
	Sampling struct {
		Days     int64 `json:"retentionDays"`
		Disabled bool  `json:"historyDisabled"`
		Active   int64 `json:"activeSeconds"`
		Idle     int64 `json:"idleSeconds"`
	} `json:"sampling"`
}

func (s *Service) ExportSettings(ctx context.Context, token string) (out SettingsExport, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.adminTx(ctx, token, event{"?", "settings_export", "policy"}, false, func(q *schema.Queries) error {
		p, err := sampling(ctx, q)
		if err != nil {
			return err
		}
		out.Version = 1
		out.Policy.IdleSeconds = s.policy.IdleSeconds
		out.Policy.LifetimeSeconds = s.policy.LifetimeSeconds
		out.Policy.FailureLimit = s.policy.FailureLimit
		out.Policy.HistoryLimit = s.policy.HistoryLimit
		out.Sampling.Days = p.Days
		out.Sampling.Disabled = p.Disabled
		out.Sampling.Active = p.Active
		out.Sampling.Idle = p.Idle
		return nil
	})
	return
}
