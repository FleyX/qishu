package remotes

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type Item struct {
	Name     string   `json:"name"`
	Provider string   `json:"provider"`
	External bool     `json:"external"`
	Version  string   `json:"version"`
	Tasks    []string `json:"tasks"`
}
type Result struct {
	Changes *Changes `json:"changes,omitempty"`
	Unit    string   `json:"unit,omitempty"`
	Code    string   `json:"code"`
	Items   []Item   `json:"items"`
	Ticket  string   `json:"ticket,omitempty"`
}
type grant struct {
	scope   [32]byte
	binding [32]byte
	until   time.Time
}
type Manager struct {
	dir, external string
	uid           uint32
	grants        map[string]grant
	run           func(context.Context, string, string) bool
}

func Native() *Manager {
	return &Manager{dir: "/etc/qishu-remotes", external: "/etc/rclone.conf", run: probe}
}

func (m *Manager) read(path string) (string, string, bool) {
	info, e := os.Lstat(path)
	if e != nil || info.Mode() != 0600 || info.Size() > 1<<20 {
		return "", "", false
	}
	st := info.Sys().(*syscall.Stat_t)
	if st.Uid != m.uid || st.Nlink != 1 {
		return "", "", false
	}
	raw, e := os.ReadFile(path)
	return string(raw), fmt.Sprint(st.Dev, st.Ino, st.Ctim), e == nil
}
func (m *Manager) inventory() (map[string]Item, map[string]string, bool) {
	items := map[string]Item{}
	configs := map[string]string{}
	fail := func() (map[string]Item, map[string]string, bool) { return nil, nil, false }
	links := map[string][]string{}
	add := func(name, provider, identity string, external bool) bool {
		key := strings.ToLower(name)
		if external {
			if !externalName.MatchString(name) || strings.TrimSpace(name) != name {
				return false
			}
		} else {
			if !namePattern.MatchString(name) {
				return false
			}
			switch provider {
			case "s3", "webdav", "sftp", "onedrive", "drive":
			default:
				return false
			}
		}
		if _, ok := items[key]; ok {
			return false
		}
		tasks := append([]string{}, links[name]...)
		for _, task := range tasks {
			if !idPattern.MatchString(task) {
				return false
			}
		}
		sort.Strings(tasks)
		version := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(identity, external, tasks))))
		items[key] = Item{name, provider, external, version, tasks}
		return true
	}
	info, e := os.Lstat(m.dir)
	if !os.IsNotExist(e) {
		if e != nil || info.Mode() != os.ModeDir|0700 || info.Sys().(*syscall.Stat_t).Uid != m.uid {
			return fail()
		}
		files, e := os.ReadDir(m.dir)
		if e != nil {
			return fail()
		}
		for _, f := range files {
			if f.Name() == "links.json" {
				raw, _, ok := m.read(filepath.Join(m.dir, f.Name()))
				if !ok || json.Unmarshal([]byte(raw), &links) != nil || links == nil {
					return fail()
				}
			}
		}
		for _, f := range files {
			if f.Name() == "links.json" || strings.HasPrefix(f.Name(), ".pending-") {
				continue
			}
			name, ok := strings.CutSuffix(f.Name(), ".conf")
			if !ok {
				return fail()
			}
			raw, identity, ok := m.read(filepath.Join(m.dir, f.Name()))
			marker, body, _ := strings.Cut(raw, "\n")
			prefix := "[" + name + "]\ntype = "
			provider, _, _ := strings.Cut(strings.TrimPrefix(body, prefix), "\n")
			if !ok || marker != fmt.Sprintf("# qishu %x", sha256.Sum256([]byte(body))) || !strings.HasPrefix(body, prefix) || !add(name, provider, identity, false) {
				return fail()
			}
			configs[name] = body
		}
	}
	// 外部文件只提取节名，不把任意后端配置交给特权进程执行。
	if _, e := os.Lstat(m.external); !os.IsNotExist(e) {
		raw, id, ok := m.read(m.external)
		if !ok {
			return fail()
		}
		section, typed := false, false
		for line := range strings.SplitSeq(raw, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
				continue
			}
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				if section && !typed {
					return fail()
				}
				section, typed = true, false
				if !add(line[1:len(line)-1], "external", id, true) {
					return fail()
				}
				continue
			}
			key, value, found := strings.Cut(line, "=")
			key = strings.TrimSpace(key)
			if !section || !found || key == "" || strings.HasPrefix(line, "[") {
				return fail()
			}
			if strings.EqualFold(key, "type") {
				if typed || key != "type" || !externalType.MatchString(strings.TrimSpace(value)) {
					return fail()
				}
				typed = true
			}
		}
		if section && !typed {
			return fail()
		}
	}
	for name := range links {
		if items[strings.ToLower(name)].Name != name {
			return fail()
		}
	}
	return items, configs, true
}

func (m *Manager) publish(name, body string, create bool) bool {
	if e := os.Mkdir(m.dir, 0700); e != nil && !os.IsExist(e) {
		return false
	}
	tmp, e := os.CreateTemp(m.dir, ".pending-")
	if e != nil {
		return false
	}
	defer os.Remove(tmp.Name())
	_, e = fmt.Fprintf(tmp, "# qishu %x\n%s", sha256.Sum256([]byte(body)), body)
	syncErr := tmp.Sync()
	if tmp.Close() != nil || e != nil || syncErr != nil {
		return false
	}
	flags := uint(0)
	if create {
		flags = unix.RENAME_NOREPLACE
	}
	return unix.Renameat2(unix.AT_FDCWD, tmp.Name(), unix.AT_FDCWD, filepath.Join(m.dir, name+".conf"), flags) == nil
}

// Helper 串行调用。确认先消费票据，再核对会话、完整输入、原文件身份和关联任务。
func (m *Manager) Apply(ctx context.Context, owner string, q Request) Result {
	conflict := Result{Code: "conflict"}
	unknown := Result{Code: "unknown"}
	if !q.Valid() || !digest.MatchString(owner) || ctx.Err() != nil {
		return conflict
	}
	q.AuthorizedTarget = ""
	ticket := q.Ticket
	g := m.grants[ticket]
	delete(m.grants, ticket)
	q.Ticket, q.Confirmed = "", false
	binding := sha256.Sum256([]byte(fmt.Sprintf("%s%#v", owner, q)))
	if ticket != "" && (g.binding != binding || !time.Now().Before(g.until)) {
		return conflict
	}
	items, configs, ok := m.inventory()
	if !ok {
		return Result{Code: "unavailable"}
	}
	if q.Action == "list" {
		out := Result{Code: "ok", Items: []Item{}}
		for _, item := range items {
			out.Items = append(out.Items, item)
		}
		sort.Slice(out.Items, func(i, j int) bool { return out.Items[i].Name < out.Items[j].Name })
		return out
	}
	key := strings.ToLower(q.Name)
	item, exists := items[key]
	if q.Action == "create" {
		if exists {
			return conflict
		}
		item = Item{Name: q.Name, Provider: q.Provider, Tasks: []string{}}
	} else if !exists || item.Name != q.Name || item.External && q.Action != "transfer" || item.Version != q.Version || q.Action == "update" && item.Provider != q.Provider {
		return conflict
	}
	out := Result{Code: "preview", Items: []Item{item}}
	var scope [32]byte
	if q.Action == "transfer" {
		out, scope = m.syncPlan(ctx, q, item, items, ticket, g)
		if out.Code != "preview" {
			return out
		}
	}
	if ticket == "" && q.Action != "test" {
		if m.grants == nil {
			m.grants = map[string]grant{}
		}
		for k, v := range m.grants {
			if time.Now().After(v.until) {
				delete(m.grants, k)
			}
		}
		if len(m.grants) >= 128 {
			return conflict
		}
		var nonce [32]byte
		rand.Read(nonce[:])
		ticket = fmt.Sprintf("%x", nonce)
		m.grants[ticket] = grant{scope, binding, time.Now().Add(2 * time.Minute)}
		out.Ticket = ticket
		return out
	}
	body := configs[q.Name]
	if q.Action == "test" {
		if !m.run(ctx, q.Name, body) {
			return Result{Code: "failed"}
		}
	} else {
		if q.Action != "unlink" {
			body, ok = render(ctx, q)
			if !ok {
				return Result{Code: "unavailable"}
			}
		}
		current, _, ok := m.inventory()
		if !ok || current[key].Version != q.Version || ctx.Err() != nil {
			return conflict
		}
		if q.Action == "unlink" {
			if len(item.Tasks) > 0 || os.Remove(filepath.Join(m.dir, q.Name+".conf")) != nil {
				return conflict
			}
		} else if !m.publish(q.Name, body, q.Action == "create") {
			return unknown
		}
	}
	after, contents, ok := m.inventory()
	if !ok || ctx.Err() != nil {
		return unknown
	}
	if q.Action == "unlink" {
		if _, exists := after[key]; exists {
			return unknown
		}
	} else if contents[q.Name] != body || q.Action == "test" && after[key].Version != q.Version {
		return unknown
	}
	return Result{Code: "ok", Items: []Item{}}
}
