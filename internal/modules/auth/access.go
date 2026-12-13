package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"log/slog"
	"net/netip"
	"time"

	"qishu/internal/config"
	"qishu/internal/database/schema"
)

// 监听实例在接受连接之前绑定代号，不从 Host、代理头或请求体推断路径。
type listenerKey struct{}

func Listener(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, listenerKey{}, id)
}

type accessTrial struct {
	config.Pending
	revision, target string
	deadline         time.Time
	timer            *time.Timer
}

func (t *accessTrial) status() *config.Pending {
	p := t.Pending
	p.Seconds = max(0, int((time.Until(t.deadline)+time.Second-1)/time.Second))
	return &p
}

func (s *Service) startTrial(ctx context.Context, tx *sql.Tx, snapshot config.Settings, m SettingsChange, e event) error {
	c, err := m.Access.Candidate(s.policy)
	if err != nil {
		return err
	}
	if s.SwitchAccess == nil {
		return config.ReadOnly
	}
	if err = snapshot.Validate(c, *m.Policy); err != nil {
		return err
	}
	id := rand.Text()
	if err = s.SwitchAccess(c, id); err == nil {
		if err = s.record(ctx, schema.New(tx), e, "success"); err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		if s.SwitchAccess(s.policy, "") != nil {
			return config.Recovery
		}
		return err
	}
	t := &accessTrial{Pending: config.Pending{ID: id, Access: c.Access(), Policy: *m.Policy}, revision: snapshot.Revision, target: e.target, deadline: time.Now().Add(120 * time.Second)}
	s.trial = t
	t.timer = time.AfterFunc(time.Until(t.deadline), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.trial == t {
			s.rollback()
		}
	})
	return nil
}

func (s *Service) rollback() {
	t := s.trial
	t.timer.Stop()
	s.trial = nil
	result := "success"
	// 退出时仅丢弃内存中的候选，磁盘仍为原配置，无需重新开放监听。
	if !s.closed && s.SwitchAccess(s.policy, "") != nil {
		result = "failed"
		s.closed = true
		slog.Error("access rollback failed; run qishu access-repair")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if s.record(ctx, schema.New(s.db), event{"@local", "rollbackAccess", t.target}, result) != nil {
		slog.Error("audit unavailable", "action", "rollbackAccess", "result", result)
	}
}

func (s *Service) StopSettings() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.trial != nil {
		s.rollback()
	}
}

func (s *Service) ConfirmAccess(ctx context.Context, token, id string) (err error) {
	e := event{"?", "confirmAccess", "access"}
	defer s.failed(ctx, &e, &err)
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	a, err := s.account(ctx, schema.New(tx), token)
	if err != nil {
		return err
	}
	e.actor = a.Username
	if a.Role != "admin" {
		return Forbidden
	}
	if id == "" {
		return Invalid
	}
	t := s.trial
	if t == nil || t.ID != id || ctx.Value(listenerKey{}) != id || !time.Now().Before(t.deadline) {
		return config.Conflict
	}
	e.target = t.target
	snapshot, err := s.policy.Settings()
	if err != nil {
		return err
	}
	if snapshot.Revision != t.revision || !time.Now().Before(t.deadline) {
		return config.Conflict
	}
	c, err := t.Access.Candidate(s.policy)
	if err != nil {
		return err
	}
	err = s.persist(ctx, tx, snapshot, c, t.Policy, &e)
	if err == nil || e.action == "settingsHistory" {
		t.timer.Stop()
		s.trial = nil
	}
	return err
}

// 本机停服救援不依赖可登录会话，仅允许恢复固定的回环边界。
func (s *Service) RepairAccess(ctx context.Context, listen string) (err error) {
	e := event{"@local", "repairAccess", "access"}
	defer s.failed(ctx, &e, &err)
	snapshot, err := s.policy.Settings()
	if err != nil {
		return err
	}
	access := s.policy.Access()
	access.Listen = listen
	access.TrustedNetworks = access.TrustedNetworks[:0]
	access.TrustedProxies = access.TrustedProxies[:0]
	if s.policy.Mode == "native" {
		access.TrustedNetworks = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	}
	c, err := access.Candidate(s.policy)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return s.persist(ctx, tx, snapshot, c, snapshot.Policy, &e)
}
