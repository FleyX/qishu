package config

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"
	"time"
)

var (
	versionID     = regexp.MustCompile(`^[A-Z2-7]{10}$`)
	Conflict      = errors.New("配置已变化")
	ReadOnly      = errors.New("配置只读")
	Recovery      = errors.New("请停服并核对配置、备份与审计")
	InvalidPolicy = errors.New("策略无效")
)

type Policy struct {
	IdleSeconds     int `json:"idleSeconds"`
	LifetimeSeconds int `json:"lifetimeSeconds"`
	FailureLimit    int `json:"failureLimit"`
	HistoryLimit    int `json:"historyLimit"`
}

func (c Config) Policy() Policy {
	return Policy{c.IdleSeconds, c.LifetimeSeconds, c.FailureLimit, c.HistoryLimit}
}

func (p Policy) apply(c Config) Config {
	c.IdleSeconds, c.LifetimeSeconds, c.FailureLimit, c.HistoryLimit = p.IdleSeconds, p.LifetimeSeconds, p.FailureLimit, p.HistoryLimit
	return c
}

type Version struct {
	Access    *Access `json:"access,omitempty"`
	ID        string  `json:"id"`
	CreatedAt int64   `json:"createdAt"`
	Policy    Policy  `json:"policy"`
}

type Settings struct {
	Access                 *Access   `json:"access,omitempty"`
	Pending                *Pending  `json:"pending,omitempty"`
	Revision               string    `json:"revision"`
	Writable               bool      `json:"writable"`
	Policy                 Policy    `json:"policy"`
	History                []Version `json:"history"`
	path, history, pending string
	raw, versions          []byte
}

// 对无法原样保留的 ACL 和扩展属性拒绝替换，目录必须允许 Web 独占写入。
func writable(path string) bool {
	dir := filepath.Dir(path)
	d, err := os.Lstat(dir)
	if err != nil || !d.IsDir() || d.Mode().Perm()&0022 != 0 || syscall.Access(dir, 7) != nil {
		return false
	}
	_, err = syscall.Getxattr(dir, "system.posix_acl_default", nil)
	if err != syscall.ENODATA && err != syscall.ENOTSUP {
		return false
	}
	f, err := os.Lstat(path)
	if err != nil || f.Mode() != 0600 || int(f.Sys().(*syscall.Stat_t).Uid) != os.Getuid() || f.Sys().(*syscall.Stat_t).Nlink != 1 {
		return false
	}
	n, err := syscall.Listxattr(path, nil)
	return n == 0 && err == nil
}

func absent(path string) bool { _, err := os.Lstat(path); return os.IsNotExist(err) }

func (c Config) Settings() (Settings, error) {
	s := Settings{Access: c.Access(), Policy: c.Policy(), History: []Version{}}
	if c.DataDir == "" || checkDataDir(c.DataDir, os.Getuid()) != nil {
		return s, Recovery
	}
	s.history = filepath.Join(c.DataDir, "settings-history.json")
	s.pending = filepath.Join(c.DataDir, "settings.pending")
	if !absent(s.pending) {
		return s, Recovery
	}
	if !absent(s.history) {
		data, err := readPrivate(s.history, os.Getuid())
		if err != nil || json.Unmarshal(data, &s.History, json.RejectUnknownMembers(true)) != nil || len(s.History) == 0 || len(s.History) > 100 {
			return s, Recovery
		}
		ids := map[string]bool{}
		for _, v := range s.History {
			if !versionID.MatchString(v.ID) || ids[v.ID] || v.CreatedAt <= 0 || v.Policy.apply(c).validate() != nil {
				return s, Recovery
			}
			if v.Access != nil {
				if _, err := v.Access.Candidate(c); err == InvalidPolicy {
					return s, Recovery
				}
			}
			ids[v.ID] = true
		}
		s.versions = data
	}
	latest, err := loadFrom(os.Getuid(), os.Geteuid(), func(path string, uid int) ([]byte, error) {
		s.path = path
		data, err := readPrivate(path, uid)
		s.raw = data
		return data, err
	})
	if err != nil || s.path == "" || !sameAccess(latest, c) {
		return s, nil
	}
	s.Policy = latest.Policy()
	s.Revision = fmt.Sprintf("%x", sha256.Sum256(append(slices.Clone(s.raw), s.versions...)))
	s.Writable = writable(s.path) && (s.versions == nil || writable(s.history))
	return s, nil
}

// 临时文件和目标同目录。返回值区分改名前失败和已替换但无法确认持久化。
func replace(path string, old, data []byte) (bool, error) {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return false, err
	}
	defer dir.Close()
	f, err := os.CreateTemp(dir.Name(), ".settings-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil || !writable(f.Name()) {
		return false, ReadOnly
	}
	if old == nil {
		// 首次发布不能覆盖并发出现的备份或未知文件。
		if err = os.Link(f.Name(), path); err != nil {
			return false, err
		}
		if err = os.Remove(f.Name()); err != nil {
			return true, err
		}
		return true, dir.Sync()
	}
	if !matches(path, old) {
		return false, Conflict
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return false, err
	}
	return true, dir.Sync()
}

// 调用方持有写锁。仅在文件重载核对通过后提交会话与审计事务。
func (s Settings) Save(c Config, p Policy, commit func(Config) error) error {
	next, history, err := s.prepare(c, p)
	if err != nil {
		return err
	}
	if _, err = replace(s.pending, nil, s.raw); err != nil {
		return Recovery
	}
	backup, err := readPrivate(s.pending, os.Getuid())
	if err != nil || !bytes.Equal(backup, s.raw) {
		return Recovery
	}
	changed, err := replace(s.path, s.raw, next)
	if changed && err == nil {
		var actual Config
		actual, err = Load()
		if err == nil && (!same(actual, p.apply(c)) || !matches(s.path, next)) {
			err = Conflict
		}
		if err == nil {
			err = commit(actual)
		}
	}
	if err != nil {
		if changed {
			if _, rollback := replace(s.path, next, s.raw); rollback != nil || !matches(s.path, s.raw) {
				return Recovery
			}
		}
	} else if _, err = replace(s.history, s.versions, history); err != nil || !matches(s.history, history) || !matches(s.path, next) {
		return Recovery
	}
	if !matches(s.pending, s.raw) || os.Remove(s.pending) != nil {
		return Recovery
	}
	return err
}

func matches(path string, data []byte) bool {
	actual, err := readPrivate(path, os.Getuid())
	return err == nil && bytes.Equal(actual, data) && writable(path)
}

func same(a, b Config) bool {
	return a.Policy() == b.Policy() && sameAccess(a, b)
}

func sameAccess(a, b Config) bool {
	return a.DataDir == b.DataDir && a.Mode == b.Mode && a.Listen == b.Listen && slices.Equal(a.TrustedNetworks, b.TrustedNetworks) && slices.Equal(a.TrustedProxies, b.TrustedProxies)
}

func (s Settings) Validate(c Config, p Policy) error {
	_, _, err := s.prepare(c, p)
	return err
}
func (s Settings) prepare(c Config, p Policy) ([]byte, []byte, error) {
	if !s.Writable {
		return nil, nil, ReadOnly
	}
	if p.apply(c).validate() != nil {
		return nil, nil, InvalidPolicy
	}
	var fields map[string]any
	if json.Unmarshal(s.raw, &fields) != nil {
		return nil, nil, ReadOnly
	}
	fields["idleSeconds"], fields["lifetimeSeconds"], fields["failureLimit"], fields["historyLimit"] = p.IdleSeconds, p.LifetimeSeconds, p.FailureLimit, p.HistoryLimit
	if !s.Access.Equal(c.Access()) {
		fields["listen"] = c.Listen
		delete(fields, "trustedNetworks")
		delete(fields, "trustedProxies")
		if c.TrustedNetworks != nil {
			fields["trustedNetworks"] = c.TrustedNetworks
		}
		if c.TrustedProxies != nil {
			fields["trustedProxies"] = c.TrustedProxies
		}
	}
	next, err := json.Marshal(fields, json.Deterministic(true))
	if err != nil {
		return nil, nil, InvalidPolicy
	}
	candidate, err := loadFrom(os.Getuid(), os.Geteuid(), func(string, int) ([]byte, error) { return next, nil })
	if err != nil || !same(candidate, p.apply(c)) || len(next) > 64<<10 {
		return nil, nil, InvalidPolicy
	}
	versions := append([]Version{{s.Access, rand.Text()[:10], time.Now().UnixMilli(), s.Policy}}, s.History...)
	history, err := json.Marshal(versions[:min(len(versions), p.HistoryLimit)])
	if err != nil || len(history) > 64<<10 {
		return nil, nil, InvalidPolicy
	}
	return next, history, nil
}

// BackupSettings 保留配置原文和历史，环境变量覆盖的运行值由调用方另外记录。
func (c Config) BackupSettings() ([]byte, []byte, error) {
	s, err := c.Settings()
	if err != nil || s.path != "" && s.Revision == "" || s.Policy != c.Policy() || !c.validBackupHistory(s.History) {
		return nil, nil, Recovery
	}
	return s.raw, s.versions, nil
}

// 轮换旧副本前按恢复时的规则核对历史，避免保留无法恢复的新副本。
func (c Config) validBackupHistory(versions []Version) bool {
	if len(versions) > c.HistoryLimit {
		return false
	}
	// 环境覆盖监听地址时，仍须校验历史中的原始访问策略。
	for _, v := range versions {
		if v.Access != nil {
			base := v.Policy.apply(c)
			base.Listen = v.Access.Listen
			if _, err := v.Access.Candidate(base); err != nil {
				return false
			}
		}
	}
	return true
}

// PrepareRestore 按当前部署环境重算生效值。配置可能位于另一个文件系统，沿用同目录替换。
func (c Config) PrepareRestore(stage, old string, effective Config) (RestoreSettings, error) {
	days := func(n int) int {
		if n == 0 {
			return 90
		}
		return n
	}
	if days(c.TaskDays) != days(effective.TaskDays) || days(c.NotificationDays) != days(effective.NotificationDays) {
		return RestoreSettings{}, fmt.Errorf("保留期不一致，请核对部署环境（备份/当前，单位为天）QISHU_TASK_DAYS %d/%d，QISHU_NOTIFICATION_DAYS %d/%d", days(effective.TaskDays), days(c.TaskDays), days(effective.NotificationDays), days(c.NotificationDays))
	}
	s, err := c.Settings()
	if err != nil || s.path != "" && !s.Writable || c.Mode != effective.Mode {
		return RestoreSettings{}, Recovery
	}
	path := filepath.Join(stage, "config.json")
	if (s.path == "") != absent(path) {
		return RestoreSettings{}, Recovery
	}
	var raw []byte
	candidate, err := loadFrom(os.Getuid(), os.Geteuid(), func(_ string, uid int) ([]byte, error) {
		raw, err = readPrivate(path, uid)
		return raw, err
	})
	effective.DataDir = c.DataDir
	if err != nil || !same(candidate, effective) {
		return RestoreSettings{}, Recovery
	}
	candidate.DataDir = stage
	history, err := candidate.Settings()
	if err != nil || !candidate.validBackupHistory(history.History) {
		return RestoreSettings{}, Recovery
	}
	if s.path == "" {
		return RestoreSettings{}, nil
	}
	if _, err = replace(filepath.Join(old, "config.json"), nil, s.raw); err != nil {
		return RestoreSettings{}, err
	}
	return RestoreSettings{path: s.path, original: s.raw, candidate: raw}, nil
}

type RestoreSettings struct {
	path                string
	original, candidate []byte
}

func (s RestoreSettings) Apply() error {
	if s.path == "" {
		return nil
	}
	_, err := replace(s.path, s.original, s.candidate)
	return err
}

func (s RestoreSettings) Verify() bool {
	return s.path == "" || matches(s.path, s.candidate)
}

// PrepareReset 沿用部署环境。仅由文件指定 native 时不能退回 mock。
func (c Config) PrepareReset() (RestoreSettings, error) {
	s, err := c.Settings()
	if err != nil || s.path != "" && !s.Writable {
		return RestoreSettings{}, Recovery
	}
	if s.path == "" {
		return RestoreSettings{}, nil
	}
	data := []byte("{}")
	if os.Getenv("QISHU_MODE") == "" && c.Mode == "native" {
		data = []byte(`{"mode":"native"}`)
	}
	next, err := loadFrom(os.Getuid(), os.Geteuid(), func(string, int) ([]byte, error) { return data, nil })
	if err != nil || next.Mode != c.Mode || next.DataDir != c.DataDir {
		return RestoreSettings{}, Recovery
	}
	return RestoreSettings{path: s.path, original: s.raw, candidate: data}, nil
}

func (s RestoreSettings) Path() string { return s.path }
