package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"errors"
	"log/slog"
	"math"
	"time"

	"qishu/internal/database/schema"
)

var (
	Forbidden    = errors.New("仅面板管理员可用")
	Confirmation = errors.New("请确认目标和影响")
	Conflict     = errors.New("账户已存在或状态已变化")
	LastAdmin    = errors.New("至少保留一名启用的面板管理员")
	Missing      = errors.New("账户不存在")
)

type Identity struct {
	Username string `json:"username"`
	Role     string `json:"role"`
}
type Account struct {
	Identity
	ID       int64 `json:"id"`
	Disabled bool  `json:"disabled"`
}
type Event struct {
	ID        int64  `json:"id"`
	Actor     string `json:"actor"`
	Action    string `json:"action"`
	Target    string `json:"target"`
	Result    string `json:"result"`
	CreatedAt int64  `json:"createdAt"`
}

type event struct{ actor, action, target string }

func (s *Service) record(ctx context.Context, q *schema.Queries, e event, result string) error {
	return q.RecordAudit(ctx, schema.RecordAuditParams{Actor: e.actor, Action: e.action, Target: e.target, Result: result, CreatedAt: s.now().UnixMilli()})
}

// 失败记录必须等业务事务回滚并归还连接，且不能写入原始错误、请求或凭据。
func (s *Service) failed(ctx context.Context, e *event, err *error) {
	if *err == nil {
		return
	}
	result := "failed"
	switch *err {
	case Forbidden, Confirmation, Unauthorized, Denied, Limited, LastAdmin:
		result = "denied"
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if s.record(ctx, schema.New(s.db), *e, result) != nil {
		slog.Error("audit unavailable", "action", e.action, "result", result)
	}
}

func (s *Service) Reject(ctx context.Context, token string, reason error) {
	e := event{"?", "request", "-"}
	if a, err := schema.New(s.db).SessionAccount(ctx, schema.SessionAccountParams{Digest: digest(token), NowNs: s.now().UnixNano()}); err == nil {
		e.actor = a.Username
	}
	s.failed(ctx, &e, &reason)
}

func (s *Service) adminRead(ctx context.Context, token, action string, read func(*schema.Queries) error) (err error) {
	e := event{"?", action, "-"}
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
	if a.Role != "admin" {
		return Forbidden
	}
	if err = read(q); err != nil {
		return err
	}
	if err = q.Touch(ctx, schema.TouchParams{Digest: digest(token), LastSeen: s.now().UnixNano()}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) Accounts(ctx context.Context, token string) ([]Account, error) {
	out := []Account{}
	err := s.adminRead(ctx, token, "accounts", func(q *schema.Queries) error {
		rows, err := q.ListAccounts(ctx)
		for _, r := range rows {
			out = append(out, Account{Identity{r.Username, r.Role}, r.ID, r.Disabled != 0})
		}
		return err
	})
	return out, err
}

func (s *Service) Audit(ctx context.Context, token string, before int64) ([]Event, error) {
	if before == 0 {
		before = math.MaxInt64
	}
	out := []Event{}
	err := s.adminRead(ctx, token, "audit", func(q *schema.Queries) error {
		rows, err := q.ListAudit(ctx, before)
		for _, r := range rows {
			out = append(out, Event(r))
		}
		return err
	})
	return out, err
}

type Mutation struct {
	Action          string `json:"action"`
	Username        string `json:"username"`
	ID              int64  `json:"id"`
	Role            string `json:"role"`
	NewPassword     string `json:"newPassword"`
	Confirmed       bool   `json:"confirmed"`
	ConfirmUsername string `json:"confirmUsername"`
	Password        string `json:"password"`
}

func (m Mutation) risk() (int, error) {
	if !username.MatchString(m.Username) || m.Role != "admin" && m.Role != "reader" {
		return 0, Invalid
	}
	if m.Action == "create" {
		if m.ID != 0 {
			return 0, Invalid
		}
		if m.Role == "reader" {
			return 1, nil
		}
		return 3, nil
	}
	if m.ID <= 0 || m.NewPassword != "" {
		return 0, Invalid
	}
	switch m.Action {
	case "disable":
	case "switch":
		if m.Role == "reader" {
			return 3, nil
		}
	case "delete", "enable":
		if m.Role == "admin" {
			return 3, nil
		}
	default:
		return 0, Invalid
	}
	return 2, nil
}

func (s *Service) Manage(ctx context.Context, token, source string, m Mutation) (err error) {
	e := event{"?", "accounts", "-"}
	defer s.failed(ctx, &e, &err)
	a, err := s.account(ctx, schema.New(s.db), token)
	if err != nil {
		return err
	}
	e.actor = a.Username
	risk, err := m.risk()
	if err == nil {
		e.action = m.Action + "_" + m.Role
		e.target = m.Username
	}
	if a.Role != "admin" {
		return Forbidden
	}
	if err != nil {
		return err
	}
	if risk >= 2 && !m.Confirmed {
		return Confirmation
	}
	if risk == 3 {
		if m.ConfirmUsername != m.Username || m.Password == "" {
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
	var h string
	if m.Action == "create" {
		h, err = hash(m.NewPassword)
		if err != nil {
			return err
		}
	}
	// bcrypt 计算期间权限和目标均可能变化，必须在独占事务内重新核对。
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
	if current != a || current.Role != "admin" {
		return Unauthorized
	}
	if err = q.Touch(ctx, schema.TouchParams{Digest: digest(token), LastSeen: s.now().UnixNano()}); err != nil {
		return err
	}
	if err = m.apply(ctx, q, h); err != nil {
		return err
	}
	count, err := q.CountAdmins(ctx)
	if err != nil {
		return err
	}
	if count == 0 {
		return LastAdmin
	}
	if err = s.record(ctx, q, e, "success"); err != nil {
		return err
	}
	return tx.Commit()
}

func (m Mutation) apply(ctx context.Context, q *schema.Queries, h string) error {
	if m.Action == "create" {
		// 避免 SQLite 删除后复用行号，旧页面不能操作同名重建账户。限制在 JS 安全整数内。
		var b [8]byte
		rand.Read(b[:])
		id := int64(binary.BigEndian.Uint64(b[:])>>12) + 1
		n, err := q.AddAccount(ctx, schema.AddAccountParams{ID: id, Username: m.Username, PasswordHash: h, Role: m.Role})
		if err == nil && n != 1 {
			return Conflict
		}
		return err
	}
	target, err := q.AccountByName(ctx, m.Username)
	if errors.Is(err, sql.ErrNoRows) {
		return Missing
	}
	if err != nil {
		return err
	}
	if target.ID != m.ID || target.Role != m.Role {
		return Conflict
	}
	switch m.Action {
	case "delete":
		return q.DeleteAccount(ctx, target.ID)
	case "switch":
		if target.Role == "admin" {
			target.Role = "reader"
		} else {
			target.Role = "admin"
		}
	case "disable", "enable":
		if (target.Disabled != 0) == (m.Action == "disable") {
			return Conflict
		}
		target.Disabled = 1 - target.Disabled
	}
	if err = q.UpdateAccount(ctx, schema.UpdateAccountParams{ID: target.ID, Role: target.Role, Disabled: target.Disabled}); err != nil {
		return err
	}
	return q.RevokeAll(ctx, target.ID)
}

// Rescan 在采集前鉴权，发布前复核会话并记录结果，采集期间不持有数据库连接。
func (s *Service) Rescan(ctx context.Context, token string, scan func(func() error) error) (err error) {
	e := event{"?", "rescan", "environment"}
	defer s.failed(ctx, &e, &err)
	check := func() error {
		a, err := s.Current(ctx, token)
		if err != nil {
			return err
		}
		e.actor = a.Username
		if a.Role != "admin" {
			return Forbidden
		}
		return nil
	}
	if err = check(); err != nil {
		return err
	}
	return scan(func() error {
		if err := check(); err != nil {
			return err
		}
		return s.record(ctx, schema.New(s.db), e, "success")
	})
}
