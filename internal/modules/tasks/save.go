package tasks

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 调度状态不写入单元元数据，但外部启停应使编辑和恢复的旧基线失效。
func editRevision(d Draft, disabled bool) string {
	if disabled {
		return hash("disabled:" + d.Revision)
	}
	return d.Revision
}

func Edit(ctx context.Context, q Request) Result {
	return edit(ctx, q, ordinaryEdit)
}

// 云同步脚本与连接关联一起维护，普通编辑和历史恢复不能绕过方向复核。
func SaveCloud(ctx context.Context, d Draft) Result {
	return edit(ctx, Request{Action: "save", Confirmed: true, AuthorizedTarget: d.Name, Draft: d}, cloudEdit)
}

type editSource uint8

const (
	ordinaryEdit editSource = iota
	cloudEdit
	scheduleEdit
	replicaEdit
	smartEdit
)

// 恢复历史版本也要检查替换后的脚本，不能只按定时器名称判断归属。
func (source editSource) permits(old, next Draft) bool {
	if source == smartEdit {
		return parseSmart(next) != nil && (old.Name == "" || parseSmart(old) != nil)
	}
	for _, script := range []string{old.Script, next.Script} {
		if strings.HasPrefix(script, smartMarker) || source != replicaEdit && strings.HasPrefix(script, replicaMarker) ||
			source != cloudEdit && strings.HasPrefix(script, "# qishu-cloud ") ||
			source != scheduleEdit && strings.HasPrefix(script, scheduleMarker) {
			return false
		}
	}
	return true
}

func edit(ctx context.Context, q Request, source editSource) Result {
	if q.Action == "openSmart" || q.Action == "saveSmart" || q.Smart != nil {
		return smart(ctx, q)
	}
	if q.IsCredential() {
		return credential(ctx, q, credentialBody)
	}
	if q.IsReplica() {
		return replicate(ctx, q)
	}
	if q.IsSchedule() {
		return scheduleSnapshot(ctx, q)
	}
	if q.Schedule != nil || q.Owner != "" {
		return Result{Code: "invalid"}
	}
	if q.IsScrub() {
		return scrub(ctx, q)
	}
	if q.Pool != "" {
		return Result{Code: "invalid"}
	}
	if q.Action == "import" || q.Action == "previewImport" {
		return importTask(ctx, q)
	}
	if q.Action == "inspect" || q.ControlChange() {
		return control(ctx, q)
	}
	d := q.Draft
	if q.Action == "preview" {
		return preview(ctx, d)
	}
	r := Result{Code: "invalid"}
	if q.Action != "open" && (!ValidName.MatchString(d.Name) || q.Action != "compare" && (q.Action != "save" || !q.Confirmed)) {
		return r
	}
	if q.Action == "save" && (!authorized(q, Draft{}) || d.User == "" || d.User == "qishu") {
		return Result{Code: "identity"}
	}
	users := accounts()
	if users == nil {
		return Result{Code: "unavailable"}
	}
	if q.Action == "open" || q.Action == "compare" {
		for u := range users {
			if u != "root" {
				r.Users = append(r.Users, u)
			}
		}
		sort.Strings(r.Users)
		if d.Name != "" {
			if !ValidName.MatchString(d.Name) {
				return r
			}
			current, issue := readDraft(d.Name, users)
			if issue != "" {
				return Result{Code: issue}
			}
			c, _ := inspect(ctx, current)
			if c == nil || len(c.Dependencies) > 0 {
				return Result{Code: "conflict"}
			}
			current.Revision = editRevision(current, !c.Enabled)
			if q.Action == "compare" {
				if d.Revision != current.Revision {
					return Result{Code: "conflict"}
				}
				body, ok := selected(current, q.Version)
				if !ok {
					return Result{Code: "script_changed"}
				}
				current.Script = body
			}
			r.Draft = current
		}
		r.Code = "ok"
		return r
	}
	old := Draft{}
	disabled := false
	if d.Revision != "" {
		var issue string
		old, issue = readDraft(d.Name, users)
		if issue != "" {
			return Result{Code: issue}
		}
		c, _ := inspect(ctx, old)
		if c == nil || c.Running || len(c.Dependencies) > 0 {
			return Result{Code: "conflict"}
		}
		disabled = !c.Enabled
		if editRevision(old, disabled) != d.Revision {
			return Result{Code: "conflict"}
		}
	} else {
		for _, n := range []string{d.Name, d.service()} {
			out, _ := run(ctx, "systemctl", "show", "-p", "LoadState", "--value", n)
			if out != "not-found" || !absent(units+n) {
				return Result{Code: "conflict"}
			}
		}
	}
	if !authorized(q, old) {
		return Result{Code: "identity"}
	}
	if q.Version != "" {
		body, ok := selected(old, q.Version)
		if !ok {
			return Result{Code: "script_changed"}
		}
		d = old
		d.Script = body
		d.Reference = ""
	}
	if !source.permits(old, d) {
		return Result{Code: "policy"}
	}
	if !canLink(ctx, d, old, users) {
		return Result{Code: "policy"}
	}
	if d.Retain < 0 || d.Retain > 100 {
		return r
	}
	d.Source = old.Source
	expired := indexVersions(&d, old)
	if users[d.User] == "" {
		return Result{Code: "identity"}
	}
	if p := preview(ctx, d); p.Code != "ok" {
		return p
	}
	ext := ""
	if d.Reference != "" {
		var ok bool
		ext, ok = external(d.Reference)
		if !ok || d.Script != "" {
			return Result{Code: "reference"}
		}
	} else if strings.TrimSpace(d.Script) == "" || len(d.Script) > 32768 || strings.ContainsRune(d.Script, 0) {
		return Result{Code: "script"}
	}
	d.Revision = revision(d, users[d.User], ext+scriptIdentity(d))
	r.Code = publish(ctx, &d, old, users, disabled)
	if r.Code == "ok" {
		r.Draft = d
		r.Draft.Revision = editRevision(d, disabled)
		for _, id := range expired {
			if _, ok := selected(old, id); !ok || os.Remove(versionPath(old.Name, id)) != nil {
				r.CleanupPending = true
			}
		}
	}
	return r
}

func show(ctx context.Context, n string) map[string]string {
	out, ok := run(ctx, "systemctl", "show", "--all", "-p", "AccuracyUSec,Type,NoNewPrivileges,InvocationID,ControlGroup,Result,ExecMainCode,ExecMainStatus,ExecMainStartTimestampMonotonic,RequiredBy,WantedBy,BoundBy,ConsistsOf,TriggeredBy,PropagatesStopTo,OnSuccess,OnFailure,Job,MainPID,ControlPID,Id,LoadState,FragmentPath,DropInPaths,NeedDaemonReload,ActiveState,UnitFileState,Unit,User,Group,Persistent,TimersCalendar,TimersMonotonic,ExecStart,ExecStartPost", n)
	p := map[string]string{}
	if !ok {
		return p
	}
	for _, line := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(line, "=")
		p[k] = v
	}
	return p
}
func verified(ctx context.Context, d Draft, active bool) bool {
	return matches(ctx, d, active, show(ctx, d.Name), show(ctx, d.service()))
}
func matches(ctx context.Context, d Draft, active bool, timer, service map[string]string) bool {
	users := accounts()
	current, issue := readDraft(d.Name, users)
	if ctx.Err() != nil || issue != "" || current != d {
		return false
	}

	for n, p := range map[string]map[string]string{d.Name: timer, d.service(): service} {
		if p["Id"] != n || p["LoadState"] != "loaded" || p["FragmentPath"] != units+n || p["NeedDaemonReload"] != "no" || p["DropInPaths"] != "" {
			return false
		}
	}
	rule := "TimersCalendar"
	if d.Boot > 0 {
		rule = "TimersMonotonic"
	}
	script := d.Reference
	if script == "" {
		script = "/run/credentials/" + d.service() + "/script"
	}
	return timer["Unit"] == d.service() && timer[rule] != "" && (timer["Persistent"] == "yes") == d.Persistent &&
		service["User"]+":"+service["Group"] == users[d.User] && d.loaded(service, script) &&
		(!active || timer["UnitFileState"] == "enabled" && timer["ActiveState"] == "active")
}

func idle(p map[string]string) bool {
	// systemd 257 在 --all 下以空 Job 表示无作业，缺少字段时无法确认。
	job, known := p["Job"]
	return known && job == "" && (p["ActiveState"] == "inactive" || p["ActiveState"] == "failed") && p["MainPID"] == "0" && p["ControlPID"] == "0"
}

func publish(ctx context.Context, next *Draft, old Draft, users map[string]string, disabled bool) (result string) {
	d := *next
	const wants = units + "timers.target.wants"
	link := wants + "/" + d.Name
	if ctx.Err() != nil {
		return "unavailable"
	}
	if !trusted(units[:len(units)-1]) {
		return "unsafe"
	}
	if absent(wants) {
		if os.Mkdir(wants, 0755) != nil || os.Chmod(wants, 0755) != nil {
			return "unsafe"
		}
	}
	if !trusted(wants) {
		return "unsafe"
	}
	previous := files{}
	if old.Name != "" {
		if disabled && !absent(link) || !disabled && !linked(d) || !idle(show(ctx, d.service())) {
			return "conflict"
		}
		previous = old.render(users[old.User])
	} else if !absent(link) {
		return "conflict"
	}
	if old.Name != "" {
		c, _ := inspect(ctx, old)
		if c == nil || c.Enabled == disabled || c.Running || len(c.Dependencies) > 0 {
			return "conflict"
		}
	}
	var staged os.FileInfo
	if d.Reference == "" {
		// 面板配置和脚本共用部署目录，不接管不可信的父级或修改已有权限。
		if !trusted(filepath.Dir(scripts)) || (absent(scripts) && os.Mkdir(scripts, 0700) != nil) || !trusted(scripts) {
			return "unsafe"
		}
		indexed := false
		for _, id := range versions(old) {
			if versionPath(old.Name, id) == d.path() {
				indexed = true
				break
			}
		}
		// 不接管同名孤立文件，也不自动重建已丢失的历史。
		if !indexed {
			if !writeFile(d.path(), "", d.Script, &staged) {
				return "unsafe"
			}
			if staged == nil {
				return "unknown"
			}
			d.Revision = revision(d, users[d.User], scriptIdentity(d))
			*next = d
		}
		if staged != nil {
			if !unchanged(d.path(), d.Script, staged) {
				return "unknown"
			}
		} else if v, ok := readFile(d.path()); !ok || v != d.Script {
			return "unsafe"
		}
	}
	ctl := func(args ...string) bool { _, ok := run(ctx, "systemctl", args...); return ok }
	changed := files{}
	linked, started := false, false
	defer func() {
		if result == "ok" {
			return
		}
		// 即使调用方断线，恢复仍有独立期限。只撤销本次已发布且内容未变的文件。
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		result = "unknown"
		stopped := !started || ctl("stop", d.Name)
		if linked {
			target, e := os.Readlink(link)
			if e != nil || target != units+d.Name || os.Remove(link) != nil {
				return
			}
		}
		if !stopped {
			return
		}
		for path, body := range changed {
			if v, ok := readFile(path); !ok || v != body {
				return
			}
			if previous[path] == "" {
				if os.Remove(path) != nil {
					return
				}
			} else if !replace(path, body, previous[path]) {
				return
			}
		}
		if !ctl("daemon-reload") {
			return
		}
		if old.Name != "" {
			if !verified(ctx, old, false) || !disabled && (!ctl("start", old.Name) || !verified(ctx, old, true)) {
				return
			}
			if disabled {
				c, _ := inspect(ctx, old)
				if c == nil || c.Enabled {
					return
				}
			}
			if staged != nil && !idle(show(ctx, d.service())) {
				return
			}
			result = "restored"
		} else if absent(link) && absent(units+d.Name) && absent(units+d.service()) {
			if staged != nil {
				for _, name := range []string{d.Name, d.service()} {
					state, ok := run(ctx, "systemctl", "show", "-p", "LoadState", "--value", name)
					if !ok || state != "not-found" {
						return
					}
				}
			}
			result = "removed"
		}
		// 只有原索引与双单元已恢复，或新任务已完全撤回，才可移除本次暂存版本。
		if staged != nil && result != "unknown" && (!unchanged(d.path(), d.Script, staged) || os.Remove(d.path()) != nil) {
			result = "unknown"
		}
	}()
	if old.Name != "" && (!ctl("stop", d.Name) || !idle(show(ctx, d.service()))) {
		return "failed"
	}
	for path, body := range d.render(users[d.User]) {
		if ctx.Err() != nil || !replace(path, previous[path], body) {
			return "failed"
		}
		changed[path] = body
	}
	// 启用前先核对已加载的实际配置，拒绝隐式覆盖和额外配置。
	if !ctl("daemon-reload") || !verified(ctx, d, false) {
		return "failed"
	}
	if disabled {
		c, _ := inspect(ctx, d)
		if c == nil || c.Enabled || c.Running || len(c.Dependencies) > 0 {
			return "failed"
		}
		return "ok"
	}
	if old.Name == "" {
		if os.Symlink(units+d.Name, link) != nil {
			return "failed"
		}
		linked = true
		if !ctl("daemon-reload") || !verified(ctx, d, false) {
			return "failed"
		}
	}
	started = true
	if !ctl("start", d.Name) || !verified(ctx, d, true) {
		return "failed"
	}
	return "ok"
}
