package tasks

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"qishu/internal/modules/zfs"
)

type ScrubPlan struct {
	History  []string `json:"history,omitempty"`
	Blocked  bool     `json:"blocked"`
	External bool     `json:"external"`
	Managed  bool     `json:"managed"`
	Next     int64    `json:"next,omitempty"`
}

var scrubPool = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]{0,254}$`)

func ValidPool(name string) bool    { return scrubPool.MatchString(name) }
func (q Request) ScrubChange() bool { return q.Action == "startScrub" || q.Action == "scheduleScrub" }

func (q Request) IsScrub() bool {
	return q.Action == "inspectScrub" || q.Action == "previewScrub" || q.ScrubChange()
}

func validScrub(q Request) bool {
	d := q.Draft
	if !q.AllowWake || !ValidPool(q.Pool) || q.Version != "" || d.Revision == "" || d != (Draft{Revision: d.Revision, Calendar: d.Calendar}) {
		return false
	}
	switch q.Action {
	case "inspectScrub":
		return !q.Confirmed && q.AuthorizedTarget == "" && d.Calendar == ""
	case "previewScrub":
		return !q.Confirmed && q.AuthorizedTarget == ""
	case "startScrub":
		return q.Confirmed && d.Calendar == "" && q.AuthorizedTarget == ""
	case "scheduleScrub":
		return q.Confirmed && d.Calendar != "" && q.AuthorizedTarget == q.Pool
	}
	return false
}

func currentScan(ctx context.Context, name string) *zfs.Scan {
	inv, err := zfs.New("native")(ctx)
	if err != nil {
		return nil
	}
	var found *zfs.Scan
	for _, p := range inv.Items {
		if p.Name == name {
			if found != nil {
				return nil
			}
			found = p.Scan
		}
	}
	return found
}

func scrub(ctx context.Context, q Request) Result {
	if !validScrub(q) {
		return Result{Code: "invalid"}
	}
	conflict := Result{Code: "conflict"}
	s := currentScan(ctx, q.Pool)
	if s == nil || s.GUID == "" || (q.Action != "inspectScrub" && !s.Idle()) {
		return conflict
	}
	// 可能访问介质的读取必须在身份复核之后。提交时也先核对预览绑定的池。
	if q.ScrubChange() {
		if !strings.HasPrefix(q.Draft.Revision, s.Revision+".") {
			return conflict
		}
	} else if q.Draft.Revision != s.Revision {
		return conflict
	}
	timer := scrubTimer(s.GUID)
	inv, err := native(ctx)
	if err != nil {
		return Result{Code: "unavailable"}
	}
	plan := ScrubPlan{Blocked: inv.Partial}
	script := scrubScript(q.Pool, s.GUID, timer)
	var schedules strings.Builder
	for _, t := range inv.Items {
		if scrubTimerPattern.MatchString(t.Name) {
			d, issue := readDraft(t.Name, accounts())
			trusted := issue == "" && verified(ctx, d, false)
			if trusted && otherScrub(d, q.Pool, s.GUID) {
				continue
			}
			if t.Name == timer && trusted && d.User == "root" && d.Script == script {
				plan.Managed = true
				if t.Next > 0 && (plan.Next == 0 || t.Next < plan.Next) {
					plan.Next = t.Next
				}
				fmt.Fprintf(&schedules, "%s|%s|%s", d.Revision, t.Boot, t.Active)
			} else {
				plan.External = true
			}
		} else if externalScrub(t, q.Pool) {
			// 与独立任务复用同一校验。核验失败时仍按外部巡检处理。
			if t.Name == "xfs_scrub_all.timer" && exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-c", scrubBody, "--check-xfs").Run() == nil {
				continue
			}
			fmt.Fprintf(&schedules, "%s|%s|%s|%v", t.Name, t.Boot, t.Active, t.Rules)
			plan.External = true
			if t.Next > 0 && (plan.Next == 0 || t.Next < plan.Next) {
				plan.Next = t.Next
			}
		}
	}
	// Debian 的包也可能使用全池 cron 作业。只识别，不导入、停用或编辑。
	if !absent("/etc/cron.d/zfsutils-linux") {
		b, ok := readFile("/etc/cron.d/zfsutils-linux")
		if !ok {
			plan.Blocked = true
		}
		schedules.WriteString(hash(b))
		disabled := debianDisabled(ctx, q.Pool)
		for _, line := range strings.Split(b, "\n") {
			if !strings.HasPrefix(strings.TrimSpace(line), "#") && strings.Contains(line, "scrub") {
				if !strings.Contains(line, "/usr/lib/zfs-linux/scrub") || !disabled {
					plan.External = true
				}
			}
		}
	}
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		plan.Blocked = true
	}
	calendar := q.Draft.Calendar
	r := Result{Code: "ok"}
	if calendar != "" {
		r = preview(ctx, q.Draft)
		if r.Code != "ok" {
			return r
		}
	}
	rev := s.Revision + "." + hash(fmt.Sprintf("%s|%s|%s|%v|%+v|%s", s.Revision, calendar, r.Zone, r.Times, plan, schedules.String()))
	if q.Action == "previewScrub" || q.Action == "inspectScrub" {
		if q.Action == "inspectScrub" {
			plan.History = zfs.ScrubHistory(ctx, q.Pool)
		}
		r.Scrub = &plan
		r.Draft = Draft{Name: timer, Revision: rev, Calendar: calendar}
		return r
	}
	if q.Draft.Revision != rev {
		return conflict
	}
	fresh := currentScan(ctx, q.Pool)
	if fresh == nil || fresh.Revision != s.Revision {
		return conflict
	}
	if q.Action == "scheduleScrub" {
		if plan.Managed || plan.External || plan.Blocked {
			return conflict
		}
		saved := Edit(ctx, Request{Action: "save", Confirmed: true, AuthorizedTarget: timer, Draft: Draft{Name: timer, Calendar: calendar, User: "root", Script: script}})
		// 只返回调度结果，独立脚本由任务编辑器管理。
		saved.Draft = Draft{Name: timer}
		return saved
	}
	cmd := exec.CommandContext(ctx, "/usr/sbin/zpool", "scrub", q.Pool)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin"}
	if cmd.Run() != nil {
		return Result{Code: "unknown"}
	}
	after := currentScan(ctx, q.Pool)
	if after == nil || after.GUID != s.GUID || after.Kind != "SCRUB" || after.Started <= s.Started || after.State != "SCANNING" && after.State != "FINISHED" {
		return Result{Code: "unknown"}
	}
	return Result{Code: "ok"}
}

func debianDisabled(ctx context.Context, pool string) bool {
	cmd := exec.CommandContext(ctx, "/usr/sbin/zfs", "get", "-H", "-o", "value", "org.debian:periodic-scrub", pool)
	out, err := cmd.Output()
	return err == nil && string(out) == "disable\n"
}

func externalScrub(t Task, pool string) bool {
	name := strings.ToLower(t.Name)
	if name == "e2scrub_all.timer" || !strings.Contains(name, "scrub") || strings.HasSuffix(name, "@.timer") {
		return false
	}
	if _, instance, ok := strings.Cut(t.Name, "@"); ok && strings.HasPrefix(name, "zfs-scrub") && !strings.Contains(instance, "\\") {
		return instance == pool+".timer"
	}
	return true
}

var scrubTimerPattern = regexp.MustCompile(`^qishu-scrub_[0-9a-f]{20}\.timer$`)
var scrubHeader = regexp.MustCompile(`^exec /usr/bin/python3 -I - '([^']+)' '([1-9][0-9]{0,19})' '`)

func scrubTimer(guid string) string { return "qishu-scrub_" + hash(guid)[:20] + ".timer" }

// 名称相似不能证明归属。调用方还要核验磁盘上的完整任务和加载状态。
func otherScrub(d Draft, pool, guid string) bool {
	m := scrubHeader.FindStringSubmatch(d.Script)
	return d.User == "root" && m != nil && ValidPool(m[1]) && m[1] != pool && m[2] != guid &&
		d.Name == scrubTimer(m[2]) && d.Script == scrubScript(m[1], m[2], d.Name)
}

//go:embed scrub.py
var scrubBody string

// 独立任务不依赖面板。参数只来自严格的池名、十进制 GUID 和派生单元名。
func scrubScript(pool, guid, timer string) string {
	return fmt.Sprintf("exec /usr/bin/python3 -I - '%s' '%s' '%s' <<'PY'\n", pool, guid, timer) + scrubBody + "PY\n"
}
