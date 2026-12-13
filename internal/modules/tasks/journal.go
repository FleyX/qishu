package tasks

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/godbus/dbus/v5"
)

type Run struct {
	signalFailure bool
	ID            string `json:"id"`
	Start         int64  `json:"start,omitempty"`
	End           int64  `json:"end,omitempty"`
	Result        string `json:"result"`
	Exit          *int64 `json:"exit,omitempty"`
}
type Line struct {
	At   int64  `json:"at"`
	Text string `json:"text"`
}
type Evidence struct {
	Service string
	Runs    []Run
	Lines   []Line
	Partial bool
}

var timerName = regexp.MustCompile(`^[a-zA-Z0-9_@:.\\-]+\.timer$`)
var serviceName = regexp.MustCompile(`^[a-zA-Z0-9_@:.\\-]+\.service$`)
var invocation = regexp.MustCompile(`^[a-f0-9]{32}$`)

func Valid(timer, id string) bool {
	return len(timer) <= 255 && timerName.MatchString(timer) && !strings.HasSuffix(timer, "@.timer") && (id == "" || invocation.MatchString(id))
}

var ErrTarget = errors.New("task target unavailable")

// 只接受定时器，从总线复核实际触发的服务，拒绝别名和未加载的目标。
func target(ctx context.Context, c *dbus.Conn, name string) (dbus.BusObject, error) {
	var path dbus.ObjectPath
	if err := c.Object(systemd, "/org/freedesktop/systemd1").CallWithContext(ctx, manager+"LoadUnit", 0, name).Store(&path); err != nil {
		return nil, err
	}
	o := c.Object(systemd, path)
	if property(o, "Unit.Id") != name || property(o, "Unit.LoadState") != "loaded" {
		return nil, ErrTarget
	}
	return o, nil
}
func property(o dbus.BusObject, key string) any {
	v, err := o.GetProperty(systemd + "." + key)
	if err != nil {
		return nil
	}
	return v.Value()
}

// 普通账户的 stdout 可能保存在按 UID 拆分的本机日志中。输出必须同时
// 匹配受信的服务和执行 ID，摘要仍只查系统日志中的 PID 1 和 Helper。
func evidenceArgs(service, id string) []string {
	args := []string{"--no-pager", "--quiet", "-o", "json"}
	if id == "" {
		args = append(args, "--system", "-n", "4000", "--output-fields=_PID,UNIT,INVOCATION_ID,MESSAGE_ID,COMMAND,EXIT_CODE,EXIT_STATUS,JOB_TYPE,JOB_RESULT,UNIT_RESULT,_UID,_SYSTEMD_UNIT,_TRANSPORT,QISHU_STOP_SERVICE,QISHU_STOP_ID", "_PID=1", "UNIT="+service, "+", "_UID=0", "_SYSTEMD_UNIT=qishu-helper.service", "_TRANSPORT=journal", "QISHU_STOP_SERVICE="+service)
	} else {
		args = append(args, "-n", "200", "--output-fields=_SYSTEMD_UNIT,_SYSTEMD_INVOCATION_ID,MESSAGE", "_SYSTEMD_UNIT="+service, "_SYSTEMD_INVOCATION_ID="+id)
	}
	return args
}

func ReadEvidence(ctx context.Context, timer, id string) (Evidence, error) {
	var out Evidence
	if !Valid(timer, id) {
		return out, ErrTarget
	}
	c, err := dbus.Connect("unix:path=/run/dbus/system_bus_socket", dbus.WithContext(ctx))
	if err != nil {
		return out, err
	}
	defer c.Close()
	t, err := target(ctx, c, timer)
	if err != nil {
		return out, err
	}
	service, _ := property(t, "Timer.Unit").(string)
	if !serviceName.MatchString(service) {
		return out, ErrTarget
	}
	o, err := target(ctx, c, service)
	if err != nil {
		return out, err
	}
	out.Service = service
	runs := map[string]*Run{}
	stops := map[string]bool{}
	args := evidenceArgs(service, id)
	err = journal(ctx, args, func(m map[string]any) {
		at, _ := strconv.ParseInt(field(m, "__REALTIME_TIMESTAMP"), 10, 64)
		if at <= 0 {
			out.Partial = true
			return
		}
		if id != "" {
			if m["_SYSTEMD_UNIT"] == service && m["_SYSTEMD_INVOCATION_ID"] == id {
				out.Lines = append(out.Lines, Line{at / 1000, redact(field(m, "MESSAGE"))})
			}
			return
		}
		if key := stopID(service, m); key != "" {
			stops[key] = true
			return
		}
		if m["_PID"] != "1" || m["UNIT"] != service {
			return
		}
		key := field(m, "INVOCATION_ID")
		if !invocation.MatchString(key) {
			out.Partial = true
			return
		}
		if runs[key] == nil {
			runs[key] = &Run{ID: key, Result: "unknown"}
		}
		runs[key].event(m, at/1000)
	})
	if id != "" && err != nil {
		return Evidence{}, err
	}
	out.Partial = out.Partial || err != nil
	if id == "" {
		// ExecMainStatus 只有在同一次执行且正常退出时才是退出码。
		raw, _ := property(o, "Unit.InvocationID").([]byte)
		key := hex.EncodeToString(raw)
		if len(raw) == 16 && key != strings.Repeat("0", 32) {
			start, _ := property(o, "Service.ExecMainStartTimestamp").(uint64)
			end, _ := property(o, "Service.ExecMainExitTimestamp").(uint64)
			code, _ := property(o, "Service.ExecMainCode").(int32)
			status, ok := property(o, "Service.ExecMainStatus").(int32)
			after, _ := property(o, "Unit.InvocationID").([]byte)
			if start > 0 && key == hex.EncodeToString(after) {
				r := runs[key]
				if r == nil {
					r = &Run{ID: key, Result: "unknown"}
					runs[key] = r
				}
				if r.Start == 0 {
					r.Start = int64(start / 1000)
				}
				if end >= start && code == 1 && ok {
					v := int64(status)
					r.Exit = &v
				}
			}
		}
		for _, r := range runs {
			r.applyStop(stops[r.ID])
			if r.Start != 0 || r.End != 0 {
				out.Runs = append(out.Runs, *r)
			} else {
				out.Partial = true
			}
		}
	}
	if property(t, "Timer.Unit") != service {
		return Evidence{}, ErrTarget
	}
	return out, nil
}
func stopID(service string, m map[string]any) string {
	id := field(m, "QISHU_STOP_ID")
	if m["_UID"] == "0" && m["_SYSTEMD_UNIT"] == "qishu-helper.service" && m["_TRANSPORT"] == "journal" && m["QISHU_STOP_SERVICE"] == service && invocation.MatchString(id) {
		return id
	}
	return ""
}

func (r *Run) applyStop(confirmed bool) {
	if confirmed && r.Result == "failed" && r.Exit == nil && r.signalFailure {
		r.Result = "stopped"
	}
}

func field(m map[string]any, k string) string { s, _ := m[k].(string); return s }
func (r *Run) event(m map[string]any, at int64) {
	switch m["MESSAGE_ID"] {
	case "98e322203f7a4ed290d09fe03c09fe15":
		if m["COMMAND"] == "ExecStart" && m["EXIT_CODE"] == "exited" {
			if v, err := strconv.ParseInt(field(m, "EXIT_STATUS"), 10, 16); err == nil && v >= 0 && v <= 255 {
				r.Exit = &v
			}
		}
	case "7d4958e842da4a758f6c1cdc7b36dcc5":
		r.Start = at
	case "7ad2d189f7e94e70a38c781354912448":
		if r.Result == "unknown" {
			r.Result = "success"
			r.End = at
		}
	case "d9b373ed55a64feb8242e02dbe79a49c":
		if r.Result != "stopped" {
			r.signalFailure = m["UNIT_RESULT"] == "signal"
			r.Result = "failed"
			r.End = at
		}
	case "9d1aaa27d60140bd96365438aad20286":
		if m["JOB_TYPE"] == "stop" && m["JOB_RESULT"] == "done" {
			r.Result = "stopped"
			r.End = at
		}
	}
}

// 非结构化输出可包含裸凭据。仅放行有限的进度、阶段和级别，其他整行隐藏。
var progress = regexp.MustCompile(`(?i)^(snapshot_(window|scope|failed|unknown|verified)|cleanup_(verified|unknown|window)|drill_verified|drill_failed|drill_unknown|replication_verified|replication_peer_failed|outside_window|interrupted|replication_conflict_or_unknown|attempt ([1-9]|1[01])|exit [0-9]{1,3}|progress( [0-9]{1,3}%)?|starting|started|finished|done|ok|success|failed|warning|error|running|stopped)$`)

func redact(s string) string {
	// Debian 的 C 与 C.UTF-8 环境使用不同的引号，只识别固定命令。
	if s == "timeout: sending signal TERM to command '/bin/sh'" || s == "timeout: sending signal TERM to command ‘/bin/sh’" {
		return "timeout"
	}
	if progress.MatchString(s) {
		return s
	}
	return "[REDACTED]"
}
func journal(ctx context.Context, args []string, visit func(map[string]any)) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/journalctl", args...)
	cmd.Env = []string{"LC_ALL=C", "SYSTEMD_COLORS=0"}
	p, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	limit := &io.LimitedReader{R: p, N: 4 << 20}
	scanner := bufio.NewScanner(limit)
	n := 0
	for scanner.Scan() {
		var m map[string]any
		if json.Unmarshal(scanner.Bytes(), &m) != nil {
			err = ErrTarget
			break
		}
		visit(m)
		n++
	}
	p.Close()
	if cmd.Wait() != nil || scanner.Err() != nil || limit.N == 0 || n >= 4000 {
		return errors.New("journal incomplete")
	}
	return err
}

// 手动复制单元回收后已无 Timer.Unit，只接受 PID 1 的失败结束事件。
var manualReplicaUnit = regexp.MustCompile(`^qishu-(replica|drill)_[0-9a-f]{20}_[0-9a-f]{12}\.service$`)

func replicaFailure(m map[string]any) (Evidence, bool) {
	unit, id := field(m, "UNIT"), field(m, "INVOCATION_ID")
	at, err := strconv.ParseInt(field(m, "__REALTIME_TIMESTAMP"), 10, 64)
	if err != nil || at < 1000 || m["_PID"] != "1" || !manualReplicaUnit.MatchString(unit) || !invocation.MatchString(id) || id == strings.Repeat("0", 32) {
		return Evidence{}, false
	}
	r := Run{ID: id, Result: "unknown"}
	r.event(m, at/1000)
	return Evidence{Service: unit, Runs: []Run{r}}, r.Result == "failed"
}

func ReplicaFailures(ctx context.Context) ([]Evidence, error) {
	var failures []Evidence
	args := []string{"--system", "--quiet", "--no-pager", "-o", "json", "-n", "3999", "--output-fields=_PID,UNIT,INVOCATION_ID,MESSAGE_ID,UNIT_RESULT", "_PID=1", "MESSAGE_ID=d9b373ed55a64feb8242e02dbe79a49c"}
	err := journal(ctx, args, func(m map[string]any) {
		if e, ok := replicaFailure(m); ok {
			failures = append(failures, e)
		}
	})
	return failures, err
}
