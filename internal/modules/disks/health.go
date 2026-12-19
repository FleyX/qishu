package disks

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

type Health struct {
	PowerAt int64    `json:"powerAt"`
	Power   string   `json:"power"`
	Last    *Reading `json:"last,omitempty"`
}
type Reading struct {
	Test    *SelfTest `json:"test,omitempty"`
	State   string    `json:"state"`
	Celsius *int      `json:"celsius,omitempty"`
	At      int64     `json:"at"`
}

// 运行时电源状态不能证明盘片是否停转。被动路径只读内核缓存。
func Power(sys fs.FS, name, seq string) string {
	base := "block/" + name + "/"
	b, err := fs.ReadFile(sys, base+"device/power/runtime_status")
	if seq == "" || read(sys, base+"diskseq") != seq || err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "failed"
	}
	switch v := strings.TrimSpace(string(b)); v {
	case "active", "suspended":
		return v
	default:
		return "unknown"
	}
}

type Check struct {
	Test        string `json:"test,omitempty"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	Ticket      string `json:"ticket,omitempty"`
	Confirmed   bool   `json:"confirmed,omitempty"`
}

var digest = regexp.MustCompile("^[0-9a-f]{64}$")

func (q Check) Valid() bool {
	return (q.Test != "" || !q.Confirmed) && (q.Test == "" || q.Test == "short" || q.Test == "long") && physical.MatchString(q.Name) && len(q.Name) <= 32 && digest.MatchString(q.Fingerprint) && q.Confirmed == (q.Ticket != "")
}

type Result struct {
	startFailed bool
	Power       *PowerSample `json:"power,omitempty"`
	Code        string       `json:"code"`
	Ticket      string       `json:"ticket,omitempty"`
	Sequence    string       `json:"sequence,omitempty"`
	Reading     *Reading     `json:"reading,omitempty"`
}
type target struct {
	name, id, seq, kind, dev, test string
	tool                           unix.Stat_t
}

const smartctl = "/usr/sbin/smartctl"

func resolve(ctx context.Context, q Check) (target, string) {
	v, err := New("native")(ctx, true)
	if err != nil {
		return target{}, "failed"
	}
	for _, d := range v.Items {
		if d.Name != q.Name || d.Identity != "known" || d.Fingerprint != q.Fingerprint || d.State != "online" {
			continue
		}
		base := "sys/block/" + d.Name + "/"
		f := os.DirFS("/")
		t := target{test: q.Test, name: d.Name, id: d.Fingerprint, seq: d.Sequence, dev: read(f, base+"dev")}
		if !deviceNumber.MatchString(t.dev) || read(f, base+"diskseq") != t.seq {
			return target{}, "changed"
		}
		switch {
		case strings.HasPrefix(d.Name, "nvme"):
			t.kind = "nvme"
		case strings.HasPrefix(d.Name, "sd") && read(f, base+"device/vendor") == "ATA":
			t.kind = "sat"
		default:
			return target{}, "unsupported"
		}
		if err := unix.Lstat(smartctl, &t.tool); err == unix.ENOENT {
			return target{}, "missing"
		} else if err != nil || t.tool.Uid != 0 || t.tool.Mode&unix.S_IFMT != unix.S_IFREG || t.tool.Mode&0122 != 0100 {
			return target{}, "failed"
		}
		t.tool.Atim = unix.Timespec{}
		return t, ""
	}
	return target{}, "changed"
}

type grant struct {
	disk  target
	owner string
	until time.Time
}

// Helper 串行处理请求。重启、过期或首次提交即失效，失败也不重试。
type Grants map[string]grant

func (g Grants) Run(ctx context.Context, q Check, owner string) Result {
	return g.runRecorded(ctx, q, owner, resolve, probeSMART, func(row evidence) error { return row.append(smartStore, 0) })
}
func (g Grants) runRecorded(ctx context.Context, q Check, owner string, lookup func(context.Context, Check) (target, string), probe func(context.Context, target, *evidence) Result, save func(evidence) error) Result {
	var row evidence
	if q.Confirmed {
		row = newManual(q)
	}
	accepted := false
	result := g.run(ctx, q, owner, func(ctx context.Context, q Check) (target, string) {
		accepted = true
		return lookup(ctx, q)
	}, func(ctx context.Context, t target) Result { return probe(ctx, t, &row) })
	if accepted && q.Confirmed {
		row.End = time.Now().UnixMilli()
		row.State = result.Code
		switch result.Code {
		case "busy":
			if result.Reading != nil && result.Reading.Test != nil && result.Reading.Test.State == "running" {
				row.State = "running"
			}
		case "started", "changed", "unsupported":
		case "missing":
			row.State = "tool"
		default:
			row.State = "unverified"
			if row.Attempt > 0 {
				row.State = "unknown"
				if result.startFailed {
					row.State = "startFailed"
					result.Code = "startFailed"
				}
			}
		}
		if save(row) != nil {
			return Result{Code: "unknown"}
		}
	}
	return result
}
func (g Grants) run(ctx context.Context, q Check, owner string, lookup func(context.Context, Check) (target, string), probe func(context.Context, target) Result) Result {
	changed := Result{Code: "changed"}
	if !q.Valid() || !digest.MatchString(owner) || ctx.Err() != nil {
		return changed
	}
	for k, v := range g {
		if !time.Now().Before(v.until) {
			delete(g, k)
		}
	}
	prior := g[q.Ticket]
	if q.Confirmed {
		delete(g, q.Ticket)
		if prior.disk.test != q.Test || prior.owner != owner || prior.disk.name != q.Name || prior.disk.id != q.Fingerprint {
			return changed
		}
	}
	t, code := lookup(ctx, q)
	if code != "" {
		return Result{Code: code}
	}
	if !q.Confirmed && q.Test != "" {
		if len(g) >= 128 {
			return Result{Code: "unavailable"}
		}
		key := rand.Text()
		g[key] = grant{t, owner, time.Now().Add(time.Minute)}
		return Result{Code: "ready", Ticket: key}
	}
	if ctx.Err() != nil || q.Confirmed && (prior.disk != t || !time.Now().Before(prior.until)) {
		return changed
	}
	r := probe(ctx, t)
	if ctx.Err() != nil {
		return Result{Code: "unknown"}
	}
	if after, code := lookup(ctx, q); code != "" || after != t {
		return Result{Code: "unknown"}
	}
	r.Sequence = t.seq
	return r
}

func probeSMART(ctx context.Context, t target, row *evidence) Result {
	unknown := Result{Code: "unknown"}
	// 自检须先核销票据。固定句柄并复核内核实例号。
	node, err := unix.Open("/dev/"+t.name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return Result{Code: "failed"}
	}
	defer unix.Close(node)
	var st unix.Stat_t
	if unix.Fstat(node, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFBLK || strconv.Itoa(int(unix.Major(st.Rdev)))+":"+strconv.Itoa(int(unix.Minor(st.Rdev))) != t.dev || ctx.Err() != nil {
		return Result{Code: "changed"}
	}
	f, err := os.OpenFile("/proc/self/fd/"+strconv.Itoa(node), os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return Result{Code: "failed"}
	}
	defer f.Close()
	fd := int(f.Fd())
	// 独立计划与手动自检共用同一块设备的排他锁，覆盖检查到启动后的复核。
	if t.test != "" && !lockSelfTest(fd) {
		return Result{Code: "busy"}
	}
	seq, err := unix.IoctlGetUint64(fd, unix.BLKGETDISKSEQ)
	if ctx.Err() != nil || err != nil || strconv.FormatUint(seq, 10) != t.seq {
		return unknown
	}
	// 主动检测不阻止健康读取，计划正持有排他锁时放弃本次归属判断。
	canReconcile := t.test == "" && unix.Flock(fd, unix.LOCK_SH|unix.LOCK_NB) == nil
	var log []entry
	var startFailed bool
	run := func(args ...string) ([]byte, int) {
		args = append(args, "-d", t.kind, "/proc/self/fd/3")
		cmd := exec.CommandContext(ctx, smartctl, args...)
		cmd.ExtraFiles = []*os.File{f}
		cmd.Env = []string{"LC_ALL=C"}
		start := len(args) > 1 && args[1] == "-t"
		if start {
			row.Attempt = time.Now().UnixMilli()
			row.Prior = log
		}
		b, status := runSMART(ctx, cmd)
		if start {
			startFailed = status >= 0 && status&7 != 0
		} else if status >= 0 && status&7 == 0 {
			log = entries(b, t.kind)
		} else {
			log = nil
		}
		return b, status
	}
	current := func() bool {
		current, code := resolve(ctx, Check{Name: t.name, Fingerprint: t.id, Test: t.test})
		return code == "" && current == t && ctx.Err() == nil
	}
	result := sampleSMART(t, run, current)
	result.startFailed = startFailed
	if canReconcile && current() {
		var report *SelfTest
		if result.Code == "ok" && result.Reading != nil {
			report = result.Reading.Test
		}
		if rows, partial := readHistory(smartStore, 0); !partial {
			if update := reconcileTest(rows, t.id, log, report, time.Now().UnixMilli()); update != nil {
				if update.append(smartStore, 0) != nil {
					return Result{Code: "unknown", Power: result.Power, Reading: result.Reading}
				}
			}
		}
	}
	return result
}

const smartLimit = 256 << 10

func runSMART(ctx context.Context, cmd *exec.Cmd) ([]byte, int) {
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, -1
	}
	// 超限时不能等待管道写端自行退出，也不解析截断的健康结论。
	b, err := io.ReadAll(io.LimitReader(stdout, smartLimit+1))
	if err != nil || len(b) > smartLimit {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, -1
	}
	err = cmd.Wait()
	if ctx.Err() != nil || cmd.ProcessState == nil || err != nil && !cmd.ProcessState.Exited() {
		return nil, -1
	}
	return b, cmd.ProcessState.ExitCode()
}

type smartHealth struct {
	SMART struct {
		Passed *bool `json:"passed"`
	} `json:"smart_status"`
	Support struct {
		Available *bool `json:"available"`
	} `json:"smart_support"`
	Temp struct {
		Current *int `json:"current"`
	} `json:"temperature"`
}

func (v smartHealth) reading(status int) Result {
	if v.Support.Available != nil && !*v.Support.Available {
		return Result{Code: "unsupported", Reading: &Reading{At: time.Now().UnixMilli(), State: "unsupported", Celsius: v.Temp.Current}}
	}
	r := &Reading{At: time.Now().UnixMilli(), State: "unknown", Celsius: v.Temp.Current}
	switch {
	case status&24 != 0 || v.SMART.Passed != nil && !*v.SMART.Passed:
		r.State = "bad"
	case status&4 == 0 && v.SMART.Passed != nil:
		r.State = "good"
	case status&4 == 0 && r.Celsius == nil:
		return Result{Code: "failed"}
	}
	if status&4 != 0 {
		return Result{Code: "failed", Reading: r}
	}
	return Result{Code: "ok", Reading: r}
}

func lockSelfTest(fd int) bool {
	return unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) == nil
}
