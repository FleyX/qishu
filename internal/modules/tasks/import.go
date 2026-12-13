package tasks

import (
	"context"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var sourceName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,180}\.timer$`)

func importName(n string) string {
	if !sourceName.MatchString(n) || strings.HasPrefix(n, "qishu-") {
		return ""
	}
	return "qishu-import_" + hash(n)[:16] + ".timer"
}

// 所有候选共享来源。即便前一个副本已移走，也不能跳过仍存在的后续任务。
const importSlots = 32

func candidate(base string, i int) string {
	if i == 0 {
		return base
	}
	return strings.TrimSuffix(base, ".timer") + "_" + strconv.Itoa(i) + ".timer"
}

func importTarget(source, name string) bool {
	base := importName(source)
	if base == "" {
		return false
	}
	for i := range importSlots {
		if candidate(base, i) == name {
			return true
		}
	}
	return false
}

// 已加载的单元可能仍在运行，即使磁盘文件已被外部移走。
func targetsUnloaded(ctx context.Context, base string) bool {
	args := []string{"show", "-p", "LoadState", "--value"}
	for i := range importSlots {
		n := candidate(base, i)
		args = append(args, n, (Draft{Name: n}).service())
	}
	out, ok := run(ctx, "systemctl", args...)
	states := strings.Fields(out)
	if !ok || len(states) != 2*importSlots {
		return false
	}
	for _, state := range states {
		if state != "not-found" {
			return false
		}
	}
	return true
}

func availableTarget(base, digest string, absentPath func(string) bool) string {
	target := ""
	for i := range importSlots {
		n := candidate(base, i)
		if !absentPath(units+n) || !absentPath(units+(Draft{Name: n}).service()) || !absentPath(timersDir+"/"+n) {
			return ""
		}
		if target == "" && absentPath(versionPath(n, "n"+digest)) {
			target = n
		}
	}
	return target
}

func sourceIdentity(timer, service, script string) (string, string) {
	if timer == "" || service == "" {
		return "", "files"
	}
	if script == "" {
		return "", "script"
	}
	return timer + service + script, ""
}

// 只接受可逐项核对的子集。拒绝续行、重复键、隐式扩展和模板以外的执行选项。
func directives(body string, allowed map[string]string) map[string]string {
	if strings.ContainsRune(body, 0) || !utf8.ValidString(body) {
		return nil
	}
	values := map[string]string{}
	section := ""
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasSuffix(line, "\\") {
			return nil
		}
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			switch line {
			case "[Unit]", "[Timer]", "[Install]", "[Service]":
			default:
				return nil
			}
			section = line
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || section == "" || allowed[k] != section || values[k] != "" || v == "" || strings.TrimSpace(v) != v {
			return nil
		}
		values[k] = v
	}
	return values
}

func parseSource(timer, service string, users map[string]string) (Draft, string) {
	t := directives(timer, map[string]string{"Description": "[Unit]", "OnCalendar": "[Timer]", "AccuracySec": "[Timer]", "Persistent": "[Timer]", "WantedBy": "[Install]"})
	if t["WantedBy"] != "timers.target" || t["AccuracySec"] != "1s" || !calendarPattern.MatchString(t["OnCalendar"]) || t["Persistent"] != "" && t["Persistent"] != "false" && t["Persistent"] != "no" {
		return Draft{}, "schedule"
	}
	s := serviceDirectives(service)
	path, ok := strings.CutPrefix(s["ExecStart"], "/bin/sh ")
	if s["Type"] != "oneshot" || s["NoNewPrivileges"] != "yes" || !ok || !pathPattern.MatchString(path) {
		return Draft{}, "command"
	}
	user := s["User"]
	if user == "" {
		user = "root"
	}
	for name, id := range users {
		uid, gid, _ := strings.Cut(id, ":")
		if (user == name || user == uid) && (s["Group"] == "" || s["Group"] == gid) {
			return Draft{Calendar: t["OnCalendar"], User: name, Reference: path}, ""
		}
	}
	return Draft{}, "identity"
}

type origin struct {
	active     bool
	draft      Draft
	body, link string
}

func source(ctx context.Context, n string, users map[string]string) (origin, string) {
	d := Draft{Name: n}
	t, s := show(ctx, n), show(ctx, d.service())
	timer, ok := readFile(units + n)
	service, valid := readFile(units + d.service())
	if !ok || !valid || strings.HasPrefix(timer, header) || strings.HasPrefix(service, header) || !trusted(timersDir) {
		return origin{}, "files"
	}
	for name, p := range map[string]map[string]string{n: t, d.service(): s} {
		if p["Id"] != name || p["LoadState"] != "loaded" || p["FragmentPath"] != units+name || p["NeedDaemonReload"] != "no" || p["DropInPaths"] != "" {
			return origin{}, "files"
		}
	}
	plan, reason := parseSource(timer, service, users)
	if reason != "" {
		return origin{}, reason
	}
	attrs := serviceDirectives(service)
	if s["User"] != attrs["User"] || s["Group"] != attrs["Group"] || s["Type"] != "oneshot" || s["NoNewPrivileges"] != "yes" ||
		!strings.Contains(s["ExecStart"], "path=/bin/sh ; argv[]=/bin/sh "+plan.Reference+" ;") {
		return origin{}, "command"
	}
	if t["AccuracyUSec"] != "1s" || t["Unit"] != d.service() || t["TimersCalendar"] == "" || t["TimersMonotonic"] != "" || t["Persistent"] != "no" {
		return origin{}, "files"
	}
	active := t["ActiveState"] == "active"
	c := timerControl(d, t, s, true)
	if c == nil || c.Running || len(c.Dependencies) > 0 {
		return origin{}, "busy"
	}
	link := ""
	if c.Enabled {
		if !linked(d) {
			return origin{}, "link"
		}
		link = fileIdentity(timersDir + "/" + n)
		if link == "" {
			return origin{}, "link"
		}
	} else if !absent(timersDir + "/" + n) {
		return origin{}, "link"
	}
	digest, ok := external(plan.Reference)
	body, read := readFile(plan.Reference)
	if !ok || !read || hash(body) != digest || len(body) > 32768 || !utf8.ValidString(body) {
		return origin{}, "script"
	}
	identity, issue := sourceIdentity(fileIdentity(units+n), fileIdentity(units+d.service()), fileIdentity(plan.Reference))
	if issue != "" {
		return origin{}, issue
	}
	plan.Source = n
	plan.Name = importName(n)
	plan.Revision = revision(plan, users[plan.User], hash(timer)+hash(service)+digest+identity)
	return origin{active, plan, body, link}, ""
}

func importTask(ctx context.Context, q Request) Result {
	a := q.Draft
	name := importName(a.Source)
	commit := q.Action == "import"
	if name == "" && !commit && Valid(a.Source, "") && a == (Draft{Source: a.Source}) && !q.Confirmed && q.Version == "" {
		return Result{Code: "ok", ReadOnly: "files"}
	}
	expected := Draft{Source: a.Source}
	if commit {
		if !importTarget(a.Source, a.Name) {
			return Result{Code: "invalid"}
		}
		expected = Draft{Name: a.Name, Source: a.Source, User: a.User, Revision: a.Revision, Reference: a.Reference}
	}
	if name == "" || q.Version != "" || commit != q.Confirmed || a != expected {
		return Result{Code: "invalid"}
	}
	users := accounts()
	if users == nil {
		return Result{Code: "unavailable"}
	}
	o, reason := source(ctx, a.Source, users)
	d := o.draft
	if reason == "" && (!o.active || o.link == "") {
		reason = "link"
	}
	if reason == "" {
		d.Name = availableTarget(name, hash(o.body), absent)
		if d.Name == "" || commit && a.Name != d.Name {
			reason = "target"
		}
	}
	if reason == "" && (!targetsUnloaded(ctx, name) || !canLink(ctx, d, Draft{}, users)) {
		reason = "target"
	}
	if reason != "" {
		if commit {
			return Result{Code: "conflict"}
		}
		return Result{Code: "ok", ReadOnly: reason}
	}
	p := preview(ctx, d)
	if p.Code != "ok" {
		return p
	}
	if !commit {
		p.Draft = d
		p.Draft.Revision = hash(d.Revision + o.link + d.Name)
		p.Draft.Script = o.body
		return p
	}
	if a.Revision != hash(d.Revision+o.link+d.Name) || a.User != d.User || a.Reference != "" && a.Reference != d.Reference {
		return Result{Code: "conflict"}
	}
	if !authorized(q, d) {
		return Result{Code: "identity"}
	}
	ext := hash(o.body)
	if a.Reference == "" {
		d.Reference = ""
		d.Script = o.body
		ext = ""
	}
	indexVersions(&d, Draft{})
	d.Revision = revision(d, users[d.User], ext+scriptIdentity(d))
	if code := publish(ctx, &d, Draft{}, users, true); code != "ok" {
		return Result{Code: code}
	}
	return transfer(ctx, o, d)
}

// 每一步只在前一步已核实后执行。失败后不复用已取消的请求期限。
type switchStep func(context.Context) bool

type TimerState struct {
	Active string `json:"active"`
	Boot   string `json:"boot"`
}
type ImportReport struct {
	Stage    string     `json:"stage"`
	Recovery string     `json:"recovery"`
	Original TimerState `json:"original"`
	Target   TimerState `json:"target"`
}

func observed(name string, p map[string]string) TimerState {
	v := TimerState{"unknown", "unknown"}
	if p["Id"] != name || p["LoadState"] != "loaded" {
		return v
	}
	if a := p["ActiveState"]; a == "active" || a == "inactive" {
		v.Active = a
	}
	if b := p["UnitFileState"]; b == "enabled" || b == "disabled" {
		v.Boot = b
	}
	return v
}

type phase struct {
	name string
	run  switchStep
}

func cutover(ctx context.Context, steps, recoveries []phase) Result {
	for _, step := range steps {
		if ctx.Err() != nil || !step.run(ctx) {
			recovery, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			report := &ImportReport{Stage: step.name, Recovery: "restored"}
			for _, r := range recoveries {
				if recovery.Err() != nil || !r.run(recovery) {
					report.Recovery = r.name
					return Result{Code: "unknown", Report: report}
				}
			}
			return Result{Code: "restored", Report: report}
		}
	}
	return Result{Code: "ok"}
}

func transfer(ctx context.Context, o origin, d Draft) Result {
	n := d.Source
	old := Draft{Name: n}
	link := timersDir + "/" + n
	check := func(ctx context.Context, active, enabled bool) bool {
		v, reason := source(ctx, n, accounts())
		return reason == "" && v.draft == o.draft && v.active == active && (v.link != "") == enabled
	}
	fresh := func(ctx context.Context, enabled bool) bool {
		c, _ := inspect(ctx, d)
		return c != nil && c.Enabled == enabled && !c.Running && len(c.Dependencies) == 0
	}
	if !fresh(ctx, false) {
		return Result{Code: "unknown"}
	}
	if v, _ := source(ctx, n, accounts()); v != o {
		return Result{Code: "conflict"}
	}
	removed := false
	newLink := timersDir + "/" + d.Name
	created := ""
	steps := []phase{
		{"stopOld", func(c context.Context) bool { return systemctl(c, "stop", n) && check(c, false, true) }},
		{"disableOld", func(c context.Context) bool {
			removed = fileIdentity(link) == o.link && unlinkTimer(old)
			return removed && systemctl(c, "daemon-reload") && check(c, false, false)
		}},
		{"enableNew", func(c context.Context) bool {
			if !fresh(c, false) || !check(c, false, false) || os.Symlink(units+d.Name, newLink) != nil {
				return false
			}
			created = fileIdentity(newLink)
			return created != "" && systemctl(c, "daemon-reload")
		}},
		{"startNew", func(c context.Context) bool {
			timer, service := show(c, d.Name), show(c, d.service())
			state := timerControl(d, timer, service, true)
			return state != nil && state.Enabled && timer["ActiveState"] == "inactive" && !state.Running && len(state.Dependencies) == 0 &&
				matches(c, d, false, timer, service) && fileIdentity(newLink) == created && linked(d) && check(c, false, false) && systemctl(c, "start", d.Name)
		}},
		{"verify", func(c context.Context) bool {
			state, _ := inspect(c, d)
			return state != nil && state.Enabled && len(state.Dependencies) == 0 && fileIdentity(newLink) == created && check(c, false, false)
		}},
	}
	stopNew := func(c context.Context) bool {
		if !fresh(c, false) {
			if created == "" || !verified(c, d, false) || !systemctl(c, "stop", d.Name) {
				return false
			}
			if !absent(newLink) && (created == "" || fileIdentity(newLink) != created || !linked(d) || !unlinkTimer(d)) {
				return false
			}
			if !systemctl(c, "daemon-reload") {
				return false
			}
		}
		return fresh(c, false)
	}
	restoreLink := func(c context.Context) bool {
		if removed {
			if !systemctl(c, "daemon-reload") || !check(c, false, false) || os.Symlink(units+n, link) != nil || !systemctl(c, "daemon-reload") {
				return false
			}
		} else if fileIdentity(link) != o.link {
			return false
		}
		return check(c, true, true) || check(c, false, true)
	}
	restoreOld := func(c context.Context) bool {
		if !check(c, true, true) {
			if !check(c, false, true) || !fresh(c, false) || !systemctl(c, "start", n) {
				return false
			}
		}
		return check(c, true, true)
	}
	result := cutover(ctx, steps, []phase{{"stopNew", stopNew}, {"restoreLink", restoreLink}, {"restoreOld", restoreOld}, {"verifyBoth", func(c context.Context) bool { return check(c, true, true) && fresh(c, false) }}})
	if r := result.Report; r != nil {
		// 重新读取原生状态，不将命令返回值或切换前的快照当作恢复证据。
		read, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		r.Original = observed(n, show(read, n))
		r.Target = observed(d.Name, show(read, d.Name))
	}
	return result
}

func originalOff(ctx context.Context, n string) bool {
	t := show(ctx, n)
	job, known := t["Job"]
	return known && job == "" && t["Id"] == n && t["ActiveState"] == "inactive" && t["UnitFileState"] == "disabled" && idle(show(ctx, Draft{Name: n}.service()))
}

func serviceDirectives(service string) map[string]string {
	return directives(service, map[string]string{"Description": "[Unit]", "Type": "[Service]", "NoNewPrivileges": "[Service]", "User": "[Service]", "Group": "[Service]", "ExecStart": "[Service]"})
}
