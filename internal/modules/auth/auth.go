// Package auth 管理独立面板账户。会话只保存随机凭据的摘要。
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"qishu/internal/modules/packages"
	"qishu/internal/modules/processes"
	"qishu/internal/modules/services"
	"regexp"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
	"qishu/internal/config"
	"qishu/internal/database/schema"
	"qishu/internal/modules/directories"
	"qishu/internal/modules/identities"
	"qishu/internal/modules/journal"
	"qishu/internal/modules/power"
	"qishu/internal/modules/tasks"
)

var (
	Invalid      = errors.New("请检查账户名和密码长度")
	Denied       = errors.New("用户名或密码错误")
	Unauthorized = errors.New("请重新登录")
	Limited      = errors.New("请稍后重试")
	username     = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)
)

type Service struct {
	ObservationOnly    bool
	fileMu             sync.Mutex
	backupMu           sync.Mutex
	backupTrial        backupTrial
	BackupMetrics      func(context.Context, string) (*os.File, error)
	packages           packageJob
	FileTransfer       func(context.Context, directories.Frame, io.Reader, io.Writer, directories.BeginPublish) directories.Result
	DirectoryOperation func(context.Context, directories.Frame) directories.Result
	ProcessOperation   func(context.Context, processes.Frame) processes.Result
	PackageScanner     packageScanner
	PackageOperation   func(context.Context, packages.Frame) packages.Result
	ServiceOperation   func(context.Context, services.Frame) services.Result
	PowerOperation     func(context.Context, power.Frame) power.Result
	IdentityOperation  func(context.Context, identities.Frame) identities.Result
	snapshotTickets    map[string]snapshotGrant
	snapshotActions    map[string]snapshotAction
	sender             channelSender
	TaskArchive        tasks.Archive
	Journal            func(context.Context, journal.Filter) (journal.Result, error)
	Protection         func(context.Context) (tasks.ProtectionEvidence, error)
	notificationDays   int
	serviceStops       serviceStops
	samplingMu         sync.Mutex
	SwitchAccess       func(config.Config, string) error
	trial              *accessTrial
	closed             bool
	scans              scanState
	db                 *sql.DB
	policy             config.Config
	now                func() time.Time
	mu                 sync.Mutex
	failures           map[string]failure
}
type failure struct {
	count int
	last  time.Time
}

func (v failure) until(limit int) time.Time {
	if n := v.count - limit; n >= 0 {
		return v.last.Add(time.Second << min(n, 6))
	}
	return time.Time{}
}

func New(db *sql.DB, c config.Config) *Service {
	days := c.NotificationDays
	if days == 0 {
		days = 90
	}
	return &Service{sender: channelSender{targets: c.NotificationTargets}, packages: newPackageJob(c.Mode), TaskArchive: tasks.Archive{DB: db, Days: c.TaskDays, Now: time.Now}, notificationDays: days, db: db, policy: c, now: time.Now, failures: make(map[string]failure)}
}

func hash(password string) (string, error) {
	if len(password) < 8 || len(password) > 72 || !utf8.ValidString(password) {
		return "", Invalid
	}
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(h), err
}

func (s *Service) Admin(ctx context.Context, name, password string, reset bool) (err error) {
	e := event{"@local", "init", "-"}
	if reset {
		e.action = "reset"
	}
	defer s.failed(ctx, &e, &err)
	if !username.MatchString(name) {
		return Invalid
	}
	e.target = name
	h, err := hash(password)
	if err != nil {
		return err
	}
	q := schema.New(s.db)
	if !reset {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		q = schema.New(tx)
		n, err := q.InitAdmin(ctx, schema.InitAdminParams{Username: name, PasswordHash: h})
		if err != nil {
			return err
		}
		if n != 1 {
			return errors.New("已有面板账户，拒绝重复初始化")
		}
		if err = s.record(ctx, q, e, "success"); err != nil {
			return err
		}
		return tx.Commit()
	}
	a, err := q.ActiveAccount(ctx, name)
	if err != nil || a.Role != "admin" {
		return errors.New("无法确认启用的面板管理员")
	}
	return s.replace(ctx, a, h, "", e)
}

func digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// ApplyPolicy 在 Web 监听前收紧旧会话，避免无人访问期间过期的凭据在下次放宽策略后复活。
func (s *Service) ApplyPolicy(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	if err = q.TightenSessions(ctx, limits(s.policy)); err != nil {
		return err
	}
	if err = q.Prune(ctx, s.now().UnixNano()); err != nil {
		return err
	}
	return tx.Commit()
}

func limits(policy config.Config) schema.TightenSessionsParams {
	return schema.TightenSessionsParams{IdleNs: int64(policy.IdleSeconds) * int64(time.Second), LifetimeNs: int64(policy.LifetimeSeconds) * int64(time.Second)}
}

func (s *Service) account(ctx context.Context, q *schema.Queries, token string) (schema.Account, error) {
	a, err := q.SessionAccount(ctx, schema.SessionAccountParams{Digest: digest(token), NowNs: s.now().UnixNano()})
	if errors.Is(err, sql.ErrNoRows) {
		if err = q.Revoke(ctx, digest(token)); err != nil {
			return a, err
		}
		err = Unauthorized
	}
	return a, err
}

func (s *Service) Current(ctx context.Context, token string) (Identity, error) {
	return s.session(ctx, token, false)
}

func (s *Service) Logout(ctx context.Context, token string) error {
	_, err := s.session(ctx, token, true)
	return err
}

func (s *Service) session(ctx context.Context, token string, revoke bool) (_ Identity, err error) {
	e := event{"?", "logout", "-"}
	if revoke {
		defer s.failed(ctx, &e, &err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Identity{}, err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	a, err := s.account(ctx, q, token)
	if err == Unauthorized {
		if commitErr := tx.Commit(); commitErr != nil {
			return Identity{}, commitErr
		}
	}
	if err != nil {
		return Identity{}, err
	}
	if revoke {
		e.actor = a.Username
		e.target = a.Username
		err = q.Revoke(ctx, digest(token))
		if err == nil {
			err = s.record(ctx, q, e, "success")
		}
	} else {
		err = q.Touch(ctx, schema.TouchParams{Digest: digest(token), LastSeen: s.now().UnixNano()})
	}
	if err != nil {
		return Identity{}, err
	}
	return Identity{a.Username, a.Role}, tx.Commit()
}

// 串行校验避免并发请求越过阈值，计算哈希期间不持有数据库事务。
func (s *Service) verify(ctx context.Context, name, password, source string) (schema.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	keys := []string{"user:" + name, "ip:" + source}
	for _, k := range keys {
		if s.failures[k].until(s.policy.FailureLimit).After(now) {
			return schema.Account{}, Limited
		}
	}
	a, err := schema.New(s.db).ActiveAccount(ctx, name)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return a, err
	}
	h := a.PasswordHash
	if err != nil {
		// 未知账户也执行相同成本的比较。
		h = "$2a$10$......................" + "..............................."
	}
	if bcrypt.CompareHashAndPassword([]byte(h), []byte(password)) == nil && err == nil && len(password) <= 72 {
		for _, k := range keys {
			delete(s.failures, k)
		}
		return a, nil
	}
	now = s.now()
	for k, v := range s.failures {
		if now.Sub(v.last) >= time.Hour {
			delete(s.failures, k)
		}
	}
	for _, k := range keys {
		v := s.failures[k]
		v.count++
		v.last = now
		s.failures[k] = v
	}
	return schema.Account{}, Denied
}

func (s *Service) Login(ctx context.Context, name, password, source string) (_ string, err error) {
	e := event{"?", "login", "-"}
	defer s.failed(ctx, &e, &err)
	if !username.MatchString(name) || password == "" {
		return "", Invalid
	}
	e.target = name
	a, err := s.verify(ctx, name, password, source)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	// 在写事务内复核，防止本机重置后旧密码仍签发新会话。
	current, err := q.ActiveAccount(ctx, name)
	if err != nil {
		return "", err
	}
	if current != a {
		return "", Denied
	}
	token := rand.Text()
	now := s.now().UnixNano()
	if err = q.Prune(ctx, now); err != nil {
		return "", err
	}
	limits := limits(s.policy)
	if err = q.AddSession(ctx, schema.AddSessionParams{Digest: digest(token), IdleNs: limits.IdleNs, LifetimeNs: limits.LifetimeNs, AccountID: a.ID, CreatedAt: now, LastSeen: now}); err != nil {
		return "", err
	}
	e.actor = a.Username
	if err = s.record(ctx, q, e, "success"); err != nil {
		return "", err
	}
	return token, tx.Commit()
}

func (s *Service) Change(ctx context.Context, token, password, next, source string) (err error) {
	e := event{"?", "change", "-"}
	defer s.failed(ctx, &e, &err)
	a, err := s.account(ctx, schema.New(s.db), token)
	if err != nil {
		return err
	}
	e.actor = a.Username
	e.target = a.Username
	checked, err := s.verify(ctx, a.Username, password, source)
	if err != nil {
		return err
	}
	if checked != a {
		return Unauthorized
	}
	h, err := hash(next)
	if err != nil {
		return err
	}
	return s.replace(ctx, a, h, token, e)
}

func (s *Service) replace(ctx context.Context, a schema.Account, h, token string, e event) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	if token != "" {
		current, err := s.account(ctx, q, token)
		if err == Unauthorized {
			if commitErr := tx.Commit(); commitErr != nil {
				return commitErr
			}
		}
		if err != nil {
			return err
		}
		if current != a {
			return Unauthorized
		}
	}
	n, err := q.SetPassword(ctx, schema.SetPasswordParams{ID: a.ID, PasswordHash: h, PreviousHash: a.PasswordHash, Role: a.Role})
	if err != nil {
		return err
	}
	if n != 1 {
		return Unauthorized
	}
	if err = q.RevokeAll(ctx, a.ID); err != nil {
		return err
	}
	if err = s.record(ctx, q, e, "success"); err != nil {
		return err
	}
	return tx.Commit()
}
