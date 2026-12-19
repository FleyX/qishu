package tasks

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

type Control struct {
	UpstreamIncomplete bool     `json:"upstreamIncomplete,omitempty"`
	Upstream           []string `json:"upstream,omitempty"`
	Downstream         string   `json:"downstream,omitempty"`
	Enabled            bool     `json:"enabled"`
	Running            bool     `json:"running"`
	Invocation         string   `json:"invocation"`
	Dependencies       []string `json:"dependencies"`
	User               string   `json:"user"`
}

func (q Request) ControlChange() bool {
	switch q.Action {
	case "enable", "disable", "run", "stop", "delete":
		return true
	}
	return false
}

const timersDir = units + "timers.target.wants"

func linked(d Draft) bool {
	target, e := os.Readlink(timersDir + "/" + d.Name)
	return e == nil && target == units+d.Name
}

func snapshotControl(d Draft, t, s map[string]string) *Control {
	return timerControl(d, t, s, false)
}

// 仅导入中间步骤允许定时器已停止但开机链接仍存在。
func timerControl(d Draft, t, s map[string]string, allowStopped bool) *Control {
	c := &Control{User: d.User, Dependencies: []string{}}
	if t["Id"] != d.Name || s["Id"] != d.service() {
		return nil
	}
	if job, ok := t["Job"]; !ok || job != "" {
		return nil
	}
	switch {
	case (t["ActiveState"] == "active" || allowStopped && t["ActiveState"] == "inactive") && t["UnitFileState"] == "enabled":
		c.Enabled = true
	case t["ActiveState"] == "inactive" && t["UnitFileState"] == "disabled":
	default:
		return nil
	}
	if !idle(s) {
		pid, e := strconv.Atoi(s["MainPID"])
		if e != nil || pid <= 1 || s["ControlPID"] != "0" || s["ActiveState"] != "activating" || !invocation.MatchString(s["InvocationID"]) {
			return nil
		}
		c.Running = true
		c.Invocation = s["InvocationID"]
	}
	for _, p := range []map[string]string{t, s} {
		for _, key := range strings.Fields("RequiredBy WantedBy BoundBy ConsistsOf TriggeredBy PropagatesStopTo OnSuccess OnFailure") {
			v, ok := p[key]
			if !ok {
				return nil
			}
			for _, n := range strings.Fields(v) {
				install := key == "WantedBy" && n == "timers.target" && p["Id"] == d.Name && c.Enabled
				trigger := key == "TriggeredBy" && n == d.Name && p["Id"] == d.service()
				if install || trigger {
					continue
				}
				c.Dependencies = append(c.Dependencies, n)
			}
		}
	}
	sort.Strings(c.Dependencies)
	return c
}

func inspect(ctx context.Context, d Draft) (*Control, map[string]string) {
	t, s := show(ctx, d.Name), show(ctx, d.service())
	if !trusted(timersDir) || !matches(ctx, d, false, t, s) {
		return nil, nil
	}
	c := snapshotControl(d, t, s)
	if c == nil || c.Enabled && !linked(d) || !c.Enabled && !absent(timersDir+"/"+d.Name) {
		return nil, nil
	}
	parents, complete := upstream(d, units, readFile)
	c.UpstreamIncomplete = !complete
	c.Upstream = parents
	c.Downstream = d.Success
	return c, s
}

func (c *Control) canDelete() bool {
	return !c.Running && !c.UpstreamIncomplete && len(c.Upstream) == 0 && c.Downstream == "" && len(c.Dependencies) == 0
}

func controlRevision(d Draft, c *Control) string {
	value := baseline(d, c)
	for _, path := range []string{units + d.Name, units + d.service(), d.path()} {
		var st unix.Stat_t
		if unix.Lstat(path, &st) != nil {
			return ""
		}
		b, _ := json.Marshal([]any{st.Dev, st.Ino, st.Ctim})
		value += string(b)
	}
	return hash(value)
}

func baseline(d Draft, c *Control) string {
	b, _ := json.Marshal(c)
	return hash(d.Revision + string(b))
}

func controlAuthorized(q Request, current Draft) bool {
	return q.Action != "enable" && q.Action != "run" || authorized(q, current)
}

func control(ctx context.Context, q Request) Result {
	n := q.Draft.Name
	if (q.Version != "" && q.Version != "smart") || !ValidName.MatchString(n) || q.Draft != (Draft{Name: n, Revision: q.Draft.Revision}) || q.ControlChange() && (!q.Confirmed || len(q.Draft.Revision) != 64) {
		return Result{Code: "invalid"}
	}
	users := accounts()
	if users == nil {
		return Result{Code: "unavailable"}
	}
	d, issue := readDraft(n, users)
	if issue != "" {
		return Result{Code: issue}
	}
	if q.Version == "smart" && parseSmart(d) == nil {
		return Result{Code: "conflict"}
	}
	if !controlAuthorized(q, d) {
		return Result{Code: "identity"}
	}
	// 在核对期间保留短命服务的原生执行证据，连接关闭即自动释放。
	bus, e := dbus.Connect("unix:path=/run/dbus/system_bus_socket", dbus.WithContext(ctx))
	if e != nil {
		return Result{Code: "unavailable"}
	}
	defer bus.Close()
	if bus.Object(systemd, "/org/freedesktop/systemd1").CallWithContext(ctx, manager+"RefUnit", 0, d.service()).Err != nil {
		return Result{Code: "unavailable"}
	}
	c, s := inspect(ctx, d)
	if c == nil {
		return Result{Code: "conflict"}
	}
	rev := controlRevision(d, c)
	if rev == "" {
		return Result{Code: "conflict"}
	}
	if q.Action == "inspect" {
		return Result{Code: "ok", Control: c, Draft: Draft{Name: n, Revision: rev}}
	}
	if rev != q.Draft.Revision || len(c.Dependencies) > 0 || ctx.Err() != nil {
		return Result{Code: "conflict"}
	}
	switch q.Action {
	case "run", "stop":
		if c.Running != (q.Action == "stop") {
			return Result{Code: "conflict"}
		}
		return Result{Code: execute(ctx, d, c, s)}
	case "enable", "disable":
		if q.Action == "enable" && d.Source != "" && !originalOff(ctx, d.Source) {
			return Result{Code: "conflict"}
		}
		if c.Enabled == (q.Action == "enable") {
			return Result{Code: "conflict"}
		}
		if schedule(ctx, d, !c.Enabled) {
			return Result{Code: "ok"}
		}
	case "delete":
		if !c.canDelete() {
			return Result{Code: "conflict"}
		}
		// 持有原 inode，防止停调度期间文件被删除后复用编号。
		held := map[string]*os.File{}
		for path := range d.render(users[d.User]) {
			fd, err := unix.Open(path, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if err != nil {
				return Result{Code: "conflict"}
			}
			f := os.NewFile(uintptr(fd), path)
			defer f.Close()
			held[path] = f
		}
		if controlRevision(d, c) != rev || !sameUnits(held) {
			return Result{Code: "conflict"}
		}
		if c.Enabled && !schedule(ctx, d, false) {
			return Result{Code: "unknown"}
		}
		if removeUnits(ctx, d, users[d.User], held, c, rev) {
			return Result{Code: "ok", DeletedCloud: strings.HasPrefix(d.Script, "# qishu-cloud ")}
		}
	}
	return Result{Code: "unknown"}
}

func systemctl(ctx context.Context, args ...string) bool {
	_, ok := run(ctx, "systemctl", args...)
	return ok
}

func execute(ctx context.Context, d Draft, c *Control, s map[string]string) string {
	if c.Running {
		// 句柄固定到原进程。打开后再次比对执行 ID，禁止按可复用的 PID 或服务名发送信号。
		pid, _ := strconv.Atoi(s["MainPID"])
		fd, e := unix.PidfdOpen(pid, 0)
		if e != nil {
			return "conflict"
		}
		defer unix.Close(fd)
		now, p := inspect(ctx, d)
		if now == nil || baseline(d, now) != baseline(d, c) || p["MainPID"] != s["MainPID"] || ctx.Err() != nil {
			return "conflict"
		}
		if p["ControlGroup"] != "/system.slice/"+d.service() || !groupPopulated("/sys/fs/cgroup"+p["ControlGroup"], true) {
			return "unknown"
		}
		if unix.PidfdSendSignal(fd, unix.SIGTERM, nil, 0) != nil {
			return "unknown"
		}
	} else if !systemctl(ctx, "start", "--no-block", "--job-mode=fail", d.service()) {
		return "unknown"
	}
	for ctx.Err() == nil {
		p := show(ctx, d.service())
		start := p["ExecMainStartTimestampMonotonic"]
		started := start != "" && start != "0" && start != s["ExecMainStartTimestampMonotonic"]
		if c.Running && idle(p) || !c.Running && started {
			if c.Running {
				if !terminated(d.service(), c.Invocation, p) {
					return "unknown"
				}
				if !groupPopulated("/sys/fs/cgroup/system.slice/"+d.service(), false) {
					time.Sleep(100 * time.Millisecond)
					continue
				}
				if !recordStop(ctx, d.service(), c.Invocation) {
					return "unknown"
				}
			}
			after, _ := inspect(ctx, d)
			if executionVerified(c, after) {
				return "ok"
			}
			return "unknown"
		}
		time.Sleep(100 * time.Millisecond)
	}
	return "unknown"
}

func executionVerified(before, after *Control) bool {
	return after != nil && after.Enabled == before.Enabled && (!before.Running || !after.Running)
}

// 主进程退出时子进程可能还在运行。只检查已核实的默认服务组，不按进程名补杀。
func groupPopulated(dir string, want bool) bool {
	data, err := os.ReadFile(dir + "/cgroup.events")
	if err != nil {
		return !want && os.IsNotExist(err) && absent(dir)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if line == "populated 1" {
			return want
		}
		if line == "populated 0" {
			return !want
		}
	}
	return false
}

func terminated(service, id string, p map[string]string) bool {
	return p["Id"] == service && p["InvocationID"] == id && p["Result"] == "signal" && p["ExecMainCode"] == "2" && p["ExecMainStatus"] == "15" && idle(p)
}

// 只在内核接受信号且 systemd 确认主进程死因后写入。日志轮转与原生事件共用保留边界。
func recordStop(ctx context.Context, service, id string) bool {
	c, err := net.DialTimeout("unixgram", "/run/systemd/journal/socket", time.Second)
	if err != nil {
		return false
	}
	defer c.Close()
	if c.SetWriteDeadline(time.Now().Add(time.Second)) != nil {
		return false
	}
	_, err = c.Write([]byte("MESSAGE=Task stopped by administrator\nQISHU_STOP_SERVICE=" + service + "\nQISHU_STOP_ID=" + id + "\n"))
	if err != nil {
		return false
	}
	// Helper 串行处理请求，回读成功后才向后续历史采集开放。
	for i := 0; i < 5 && ctx.Err() == nil; i++ {
		found := false
		args := []string{"--system", "--quiet", "--no-pager", "-o", "json", "-n", "1", "_UID=0", "_SYSTEMD_UNIT=qishu-helper.service", "_TRANSPORT=journal", "QISHU_STOP_SERVICE=" + service, "QISHU_STOP_ID=" + id}
		if journal(ctx, args, func(m map[string]any) { found = stopID(service, m) == id }) == nil && found {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func unlinkTimer(d Draft) bool {
	dir, e := os.MkdirTemp(units, ".qishu-link-")
	if e != nil {
		return false
	}
	defer os.Remove(dir)
	link, tmp := timersDir+"/"+d.Name, dir+"/"+d.Name
	if os.Rename(link, tmp) != nil {
		return false
	}
	target, e := os.Readlink(tmp)
	if e == nil && target == units+d.Name && os.Remove(tmp) == nil {
		return true
	}
	unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, link, unix.RENAME_NOREPLACE)
	return false
}

func schedule(ctx context.Context, d Draft, enable bool) (ok bool) {
	link := timersDir + "/" + d.Name
	if enable {
		if os.Symlink(units+d.Name, link) != nil {
			return false
		}
		// 启用失败时只撤销本次创建的链接，不重启脚本或覆盖外部链接。
		info, err := os.Lstat(link)
		if err != nil {
			return false
		}
		defer func() {
			if ok {
				return
			}
			current, err := os.Lstat(link)
			if err != nil || !os.SameFile(info, current) || !linked(d) {
				return
			}
			recovery, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			if verified(recovery, d, false) && systemctl(recovery, "stop", d.Name) && unlinkTimer(d) {
				systemctl(recovery, "daemon-reload")
			}
		}()
	} else if !systemctl(ctx, "stop", d.Name) || !linked(d) || !unlinkTimer(d) {
		return false
	}
	if !systemctl(ctx, "daemon-reload") || !verified(ctx, d, false) || enable && (d.Source != "" && !originalOff(ctx, d.Source) || !systemctl(ctx, "start", d.Name)) {
		return false
	}
	c, _ := inspect(ctx, d)
	return c != nil && c.Enabled == enable
}

func restoreUnit(tmp, path string) error {
	return unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, path, unix.RENAME_NOREPLACE)
}

func sameUnit(f *os.File, path string) bool {
	original, err := f.Stat()
	current, e := os.Lstat(path)
	return err == nil && e == nil && original.Mode().IsRegular() && os.SameFile(original, current)
}
func sameUnits(held map[string]*os.File) bool {
	for path, f := range held {
		if !sameUnit(f, path) {
			return false
		}
	}
	return true
}
func removeUnits(ctx context.Context, d Draft, identity string, held map[string]*os.File, before *Control, rev string) bool {
	c, _ := inspect(ctx, d)
	if controlRevision(d, before) != rev || !sameUnits(held) || c == nil || c.Enabled || !c.canDelete() {
		return false
	}
	// 先移到同文件系统的私有目录再比对，失败只恢复空缺路径，不覆盖外部替换。
	dir, e := os.MkdirTemp(units, ".qishu-delete-")
	if e != nil {
		return false
	}
	defer os.Remove(dir)
	moved := map[string]string{}
	committed := false
	defer func() {
		if !committed {
			for path, tmp := range moved {
				restoreUnit(tmp, path)
			}
			recovery, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			systemctl(recovery, "daemon-reload")
		}
	}()
	for path, body := range d.render(identity) {
		tmp := dir + "/" + strings.TrimPrefix(path, units)
		if ctx.Err() != nil || !sameUnit(held[path], path) || unix.Renameat2(unix.AT_FDCWD, path, unix.AT_FDCWD, tmp, unix.RENAME_NOREPLACE) != nil {
			return false
		}
		moved[path] = tmp
		if v, ok := readFile(tmp); !ok || v != body || !sameUnit(held[path], tmp) {
			return false
		}
	}
	if !systemctl(ctx, "daemon-reload") {
		return false
	}
	for _, n := range []string{d.Name, d.service()} {
		state, _ := run(ctx, "systemctl", "show", "-p", "LoadState", "--value", n)
		if state != "not-found" || !absent(units+n) {
			return false
		}
	}
	for path, tmp := range moved {
		if !sameUnit(held[path], tmp) {
			return false
		}
	}
	committed = true
	for _, tmp := range moved {
		if os.Remove(tmp) != nil {
			return false
		}
	}
	return true
}
