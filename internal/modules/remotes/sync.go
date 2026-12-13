package remotes

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"qishu/internal/modules/tasks"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

//go:embed sync.py
var runner string

type Plan struct {
	Local     string `json:"local"`
	Path      string `json:"path"`
	Mode      string `json:"mode"`
	Direction string `json:"direction"`
	Task      string `json:"task,omitempty"`
	Calendar  string `json:"calendar,omitempty"`
	Window    string `json:"window,omitempty"`
	Success   string `json:"success,omitempty"`
}
type job struct {
	Plan
	Name     string          `json:"name"`
	External bool            `json:"external,omitempty"`
	Identity json.RawMessage `json:"identity,omitempty"`
	Snapshot string          `json:"snapshot,omitempty"`
}
type Changes struct {
	Added       int `json:"added"`
	Overwritten int `json:"overwritten"`
	Deleted     int `json:"deleted"`
}

var localDir = regexp.MustCompile(`^/srv/qishu-sync/[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)
var remoteDir = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_./-]{0,511}$`)
var hours = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]-([01][0-9]|2[0-3]):[0-5][0-9]$`)

func (q Request) Target() string {
	if q.Direction == "download" {
		return q.Local
	}
	return q.Name + ":" + q.Path
}

func (q Request) validPlan() bool {
	if !q.AllowWake || !digest.MatchString(q.Version) || q.Provider+q.User+q.Endpoint+q.Secret+q.Region+q.DriveID+q.DriveType != "" {
		return false
	}
	if !localDir.MatchString(q.Local) || !remoteDir.MatchString(q.Path) || filepath.Clean(q.Path) != q.Path {
		return false
	}
	if q.Mode != "copy" && q.Mode != "sync" || q.Direction != "upload" && q.Direction != "download" {
		return false
	}
	if q.Confirmed && q.AuthorizedTarget != q.Target() || !q.Confirmed && q.AuthorizedTarget != "" {
		return false
	}
	if q.Task == "" {
		return q.Calendar+q.Window+q.Success == ""
	}
	return tasks.ValidName.MatchString(q.Task) && q.Calendar != "" &&
		(q.Success == "" || tasks.ValidName.MatchString(q.Success) && q.Success != q.Task) &&
		(q.Window == "" || hours.MatchString(q.Window) && q.Window[:5] != q.Window[6:])
}

func encoded(j job) string {
	b, _ := json.Marshal(j)
	return base64.StdEncoding.EncodeToString(b)
}

func manualArgs(unit string, j job) []string {
	return []string{"--unit=" + unit, "--property=Type=exec", "--property=NoNewPrivileges=yes", "--", "/usr/bin/python3", "-I", "-c", runner, encoded(j), "run"}
}

func scheduledScript(j job) string {
	// 计划每次都要重新核实目录身份，但不能绑定上次预览时的文件清单。
	j.Snapshot = ""
	return fmt.Sprintf("# qishu-cloud %s\nexec /usr/bin/python3 -I - '%s' run <<'PY'\n%s\nPY\n", j.Name, encoded(j), runner)
}

func scan(ctx context.Context, j job) (Changes, job, bool) {
	var r struct {
		Changes
		Identity json.RawMessage
		Snapshot string
	}
	window := j.Window
	j.Window = ""
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-c", runner, encoded(j), "preview")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	b, e := cmd.Output()
	if e != nil || json.Unmarshal(b, &r) != nil || len(r.Identity) == 0 || !digest.MatchString(r.Snapshot) {
		return Changes{}, j, false
	}
	j.Window = window
	j.Identity, j.Snapshot = r.Identity, r.Snapshot
	return r.Changes, j, true
}

func (m *Manager) links(items map[string]Item, name, task string, add bool) bool {
	links := map[string][]string{}
	for _, i := range items {
		list := slices.DeleteFunc(slices.Clone(i.Tasks), func(s string) bool { return s == task })
		if add && i.Name == name {
			list = append(list, task)
		}
		if len(list) > 0 {
			links[i.Name] = list
		}
	}
	b, e := json.Marshal(links)
	if e != nil || len(b) > 1<<20 {
		return false
	}
	if e := os.Mkdir(m.dir, 0700); e != nil && !os.IsExist(e) {
		return false
	}
	f, e := os.CreateTemp(m.dir, ".pending-")
	if e != nil {
		return false
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	syncErr := f.Sync()
	return f.Close() == nil && e == nil && syncErr == nil && os.Rename(f.Name(), filepath.Join(m.dir, "links.json")) == nil
}

func (m *Manager) Forget(task string) bool {
	items, _, ok := m.inventory()
	if !ok {
		return false
	}
	for _, i := range items {
		if slices.Contains(i.Tasks, task) {
			return m.links(items, "", task, false)
		}
	}
	return true
}

func (m *Manager) syncPlan(ctx context.Context, q Request, item Item, items map[string]Item, ticket string, g grant) (Result, [32]byte) {
	var key [32]byte
	conflict := Result{Code: "conflict"}
	d := tasks.Draft{Name: q.Task, Calendar: q.Calendar, Success: q.Success, User: "root"}
	if q.Task != "" {
		if tasks.Edit(ctx, tasks.Request{Action: "preview", Draft: d}).Code != "ok" {
			return conflict, key
		}
		for _, i := range items {
			if slices.Contains(i.Tasks, q.Task) {
				if i.Name != q.Name {
					return conflict, key
				}
				old := tasks.Edit(ctx, tasks.Request{Action: "open", Draft: tasks.Draft{Name: q.Task}})
				if old.Code != "ok" || old.Draft.User != "root" || !strings.HasPrefix(old.Draft.Script, "# qishu-cloud "+q.Name+"\n") {
					return conflict, key
				}
				d.Revision = old.Draft.Revision
			}
		}
	}
	changes, j, ok := scan(ctx, job{Plan: q.Plan, Name: q.Name, External: item.External})
	if !ok {
		return Result{Code: "failed"}, key
	}

	key = sha256.Sum256([]byte(encoded(j) + d.Revision))
	if ticket == "" {
		return Result{Code: "preview", Items: []Item{item}, Changes: &changes}, key
	}
	current, _, ok := m.inventory()
	if !ok || current[strings.ToLower(q.Name)].Version != item.Version || key != g.scope || ctx.Err() != nil || !time.Now().Before(g.until) {
		return conflict, key
	}
	unknown := Result{Code: "unknown"}
	out := Result{Code: "ok", Items: []Item{}}
	if q.Task == "" {
		out.Unit = "qishu-cloud-" + ticket[:24] + ".service"
		cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", manualArgs(out.Unit, j)...)
		if cmd.Run() != nil {
			return unknown, key
		}
		return out, key
	}
	d.Script = scheduledScript(j)
	if d.Revision == "" && !m.links(items, q.Name, q.Task, true) {
		return conflict, key
	}
	saved := tasks.SaveCloud(ctx, d)
	if saved.Code != "ok" {
		if saved.Code == "unknown" || d.Revision == "" && !m.links(items, q.Name, q.Task, false) {
			return unknown, key
		}
		return conflict, key
	}
	return out, key
}

// 总览只识别完整的受管模板，不读取连接配置或探测本地目录。
func CloudSchedule(d tasks.Draft) bool {
	_, rest, _ := strings.Cut(d.Script, "\n")
	_, encoded, _ := strings.Cut(rest, "'")
	key, _, _ := strings.Cut(encoded, "'")
	raw, e := base64.StdEncoding.DecodeString(key)
	var j job
	return e == nil && json.Unmarshal(raw, &j) == nil && j.Task == d.Name && scheduledScript(j) == d.Script
}
