package power

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const maxRecordSize = 256 << 10
const stateDir = "/var/lib/qishu-power"
const window = 30 * time.Second

type Plan struct {
	ID     string `json:"id,omitempty"`
	Source string `json:"source"`
	Action string `json:"action"`
	At     int64  `json:"at"`
	State  string `json:"state"`
}
type record struct {
	Plan
	Host, Boot string
	Impact     Impact
}
type scheduler struct {
	dir      string
	external func(context.Context) (*Plan, error)
	arm      func(context.Context, Plan) bool
	now      func() time.Time
}

func nativeScheduler() *scheduler {
	return &scheduler{stateDir, logind, arm, time.Now}
}

var scheduled = regexp.MustCompile(`^\(st\) "(|poweroff|reboot)" ([0-9]+)$`)

func logind(ctx context.Context) (*Plan, error) {
	b := output(ctx, "/usr/bin/busctl", "--system", "get-property", "org.freedesktop.login1", "/org/freedesktop/login1", "org.freedesktop.login1.Manager", "ScheduledShutdown")
	return parseLogind(b)
}

func parseLogind(b []byte) (*Plan, error) {
	v := scheduled.FindStringSubmatch(strings.TrimSpace(string(b)))
	if v == nil {
		return nil, errors.New("logind unavailable")
	}
	if v[1] == "" && (v[2] == "0" || v[2] == "18446744073709551615") {
		return nil, nil
	}
	us, e := strconv.ParseInt(v[2], 10, 64)
	if e != nil || us < 1000000 || v[1] == "" {
		return nil, errors.New("unknown schedule")
	}
	return &Plan{Source: "logind", At: us / 1000000, Action: v[1], State: "pending"}, nil
}

func unit(id string) string { return "qishu-power-" + id }

func arm(ctx context.Context, p Plan) bool {
	if output(ctx, "/usr/bin/systemd-run", "--quiet", "--collect", "--unit="+unit(p.ID), "--on-calendar=@"+strconv.FormatInt(p.At, 10), "--timer-property=AccuracySec=1s", "--timer-property=Persistent=false", "/usr/local/bin/qishu", "power-due", p.ID) == nil {
		return false
	}
	return strings.TrimSpace(string(output(ctx, "/usr/bin/systemctl", "is-active", unit(p.ID)+".timer"))) == "active"
}

func noACL(path, kind string) bool {
	_, err := syscall.Getxattr(path, "system.posix_acl_"+kind, nil)
	return err == syscall.ENODATA || err == syscall.ENOTSUP
}

// 锁定目录，原子替换记录时锁仍有效。已取消的定时器即使被唤醒也无法消费新计划。
func (s *scheduler) locked(fn func(*record) string) string {
	if e := os.Mkdir(s.dir, 0700); e != nil && !os.IsExist(e) {
		return "unavailable"
	}
	info, e := os.Lstat(s.dir)
	if e != nil || !info.IsDir() || !noACL(s.dir, "default") || !noACL(s.dir, "access") || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return "unavailable"
	}
	d, e := os.Open(s.dir)
	if e != nil {
		return "unavailable"
	}
	defer d.Close()
	if syscall.Flock(int(d.Fd()), syscall.LOCK_EX) != nil {
		return "unavailable"
	}
	var r record
	path := s.dir + "/plan"
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return fn(&r)
	}
	if e != nil || !safeRecord(path, st) {
		return "unavailable"
	}
	b, e := os.ReadFile(path)
	if e != nil || json.Unmarshal(b, &r) != nil || !r.valid() {
		return "unavailable"
	}
	// 只覆盖本版本生成的规范记录，拒绝带未知字段或重复字段的内容。
	canonical, e := json.Marshal(r)
	if e != nil || !bytes.Equal(b, canonical) {
		return "unavailable"
	}
	return fn(&r)
}

func safeRecord(path string, st os.FileInfo) bool {
	stat := st.Sys().(*syscall.Stat_t)
	return st.Mode().IsRegular() && st.Mode().Perm() == 0600 && stat.Uid == uint32(os.Geteuid()) &&
		stat.Nlink == 1 && st.Size() <= maxRecordSize && noACL(path, "access")
}

func (r record) valid() bool {
	switch r.State {
	case "pending", "cancelled", "missed", "unverified", "added", "conflict", "unknown", "accepted", "failed":
	default:
		return false
	}
	return digest.MatchString(r.ID) && r.Source == "qishu" && (r.Action == "poweroff" || r.Action == "reboot") && r.At > 0 && r.At <= 253402300799 && digest.MatchString(r.Boot) && hostname.MatchString(r.Host) && r.Impact != nil
}

func (s *scheduler) save(r *record, state string) bool {
	r.State = state
	b, e := json.Marshal(r)
	if e != nil || len(b) > maxRecordSize {
		return false
	}
	f, e := os.CreateTemp(s.dir, ".new")
	if e != nil {
		return false
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	ok := e == nil && f.Sync() == nil
	if f.Close() != nil || !ok || !noACL(f.Name(), "access") {
		return false
	}
	// 建立定时器或采集业务可能耗时，发布前再次排除异常链接及扩展权限。
	path := s.dir + "/plan"
	st, err := os.Lstat(path)
	if !os.IsNotExist(err) && (err != nil || !safeRecord(path, st)) {
		return false
	}
	if os.Rename(f.Name(), path) != nil {
		return false
	}
	d, e := os.Open(s.dir)
	if e != nil {
		return false
	}
	defer d.Close()
	if d.Sync() != nil {
		return false
	}
	actual, e := os.ReadFile(s.dir + "/plan")
	return e == nil && bytes.Equal(b, actual)
}

func (s *scheduler) expire(r *record, boot string) bool {
	if r.State != "pending" || r.Boot == boot && s.now().Before(time.Unix(r.At, 0).Add(window)) {
		return true
	}
	return s.save(r, "missed")
}

func (s *scheduler) status(ctx context.Context, out *Result) {
	code := s.locked(func(r *record) string {
		if !s.expire(r, out.Boot) {
			return "unknown"
		}
		if r.ID != "" {
			out.Plan = &r.Plan
		}
		var e error
		out.External, e = s.external(ctx)
		if e != nil {
			return "unknown"
		}
		return "ok"
	})
	out.Unverified = code != "ok"
}

func (s *scheduler) check(ctx context.Context, q Request, r *record, boot string) (*Plan, string) {
	if !s.expire(r, boot) {
		return nil, "unavailable"
	}
	if q.Action == "cancelPlan" {
		if r.State != "pending" || q.PlanID != r.ID {
			return nil, "expired"
		}
		return &r.Plan, ""
	}
	if r.State == "pending" {
		return nil, "conflict"
	}
	p, e := s.external(ctx)
	if e != nil {
		return nil, "unavailable"
	}
	if p != nil {
		return nil, "conflict"
	}
	if q.At <= s.now().Unix() || q.At > 253402300799 {
		return nil, "expired"
	}
	action := "poweroff"
	if q.Action == "scheduleReboot" {
		action = "reboot"
	}
	return &Plan{Source: "qishu", Action: action, At: q.At, State: "pending"}, ""
}

func (s *scheduler) preview(ctx context.Context, q Request, boot string) (p *Plan, previous Plan, code string) {
	code = s.locked(func(r *record) string { p, code = s.check(ctx, q, r, boot); previous = r.Plan; return code })
	return
}

func (s *scheduler) commit(ctx context.Context, q Request, host, boot string, a Impact, until time.Time, previous Plan, result *Plan) string {
	return s.locked(func(r *record) string {
		p, code := s.check(ctx, q, r, boot)
		if code != "" {
			return code
		}
		// 预览后若另一计划已到点，Web 可能尚未持久化其通知。
		if previous != r.Plan {
			return "expired"
		}
		if !s.now().Before(until) || ctx.Err() != nil {
			return "expired"
		}
		if q.Action == "cancelPlan" {
			if !s.save(r, "cancelled") {
				return "unknown"
			}
			*result = r.Plan
			return "cancelled"
		}
		var nonce [32]byte
		rand.Read(nonce[:])
		p.ID = fmt.Sprintf("%x", nonce)
		next := record{*p, host, boot, a}
		// 为最长终态预留空间，避免预约后无法消费或取消。
		largest := next
		largest.State = "unverified"
		if b, err := json.Marshal(largest); err != nil || len(b) > maxRecordSize {
			return "unavailable"
		}
		if !s.arm(ctx, *p) {
			return "failed"
		}
		// 先建无权执行的唤醒器，复核冲突后才发布执行许可。
		if _, code = s.check(ctx, q, r, boot); code != "" {
			return code
		}
		if ctx.Err() != nil || !s.now().Before(until) {
			return "expired"
		}
		if !s.save(&next, "pending") {
			return "unknown"
		}
		*result = next.Plan
		return "scheduled"
	})
}

func risk(before, after Impact, self string) string {
	for _, k := range []string{"users", "tasks", "smb", "nfs", "backup", "storage", "replica", "scan", "processes"} {
		if before[k] == nil || after[k] == nil {
			return "unverified"
		}
	}
	for k, list := range after {
		if list == nil || before[k] == nil {
			return "unverified"
		}
		counts := map[string]int{}
		for _, v := range *before[k] {
			counts[v]++
		}
		for _, v := range *list {
			if k == "tasks" && strings.HasPrefix(v, self+".service ") {
				continue
			}
			counts[v]--
			if counts[v] < 0 {
				return "added"
			}
		}
	}
	return ""
}

func (m *Manager) due(ctx context.Context, id string) string {
	s := m.schedule
	return s.locked(func(r *record) string {
		if r.ID != id || r.State != "pending" {
			return "stale"
		}
		finish := func(state string) string {
			if !s.save(r, state) {
				return "unknown"
			}
			return state
		}
		host, boot := m.identity()
		valid := func() bool {
			now := s.now()
			return boot == r.Boot && now.Unix() >= r.At && now.Before(time.Unix(r.At, 0).Add(window))
		}
		if !valid() {
			return finish("missed")
		}
		if host != r.Host {
			return finish("unverified")
		}
		if reason := risk(r.Impact, m.inspect(ctx), unit(id)); reason != "" {
			return finish(reason)
		}
		other, err := s.external(ctx)
		h, b := m.identity()
		if err != nil || ctx.Err() != nil || h != host || b != boot {
			return finish("unverified")
		}
		if other != nil {
			return finish("conflict")
		}
		if !valid() {
			return finish("missed")
		}
		// 先持久化消费，再请求电源动作。掉电或断线后绝不重放。
		if !s.save(r, "unknown") {
			return "unknown"
		}
		if !valid() {
			return finish("missed")
		}
		return finish(m.execute(ctx, r.Action))
	})
}

func RunDue(id string) error {
	if os.Geteuid() != 0 || !digest.MatchString(id) {
		return errors.New("invalid power plan")
	}
	ctx, cancel := context.WithTimeout(context.Background(), window)
	defer cancel()
	state := Native().due(ctx, id)
	fmt.Println("power_plan", id, state)
	if state == "unavailable" || state == "unknown" || state == "failed" {
		return errors.New("power plan " + state)
	}
	return nil
}
