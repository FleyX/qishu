package identities

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"os"
	"os/exec"
	"qishu/internal/modules/tasks"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

type local struct{}

var unsafe = errors.New("unverified local identity")

func reason(name string, id int) string {
	if !ordinary(id) {
		return "system"
	}
	if strings.HasPrefix(name, "systemd-") || strings.HasPrefix(name, "qishu-") {
		return "privileged"
	}
	if !validName.MatchString(name) {
		return "unsupported"
	}
	switch name {
	case "root", "qishu", "sudo", "wheel", "admin", "adm", "docker", "lxd", "incus", "incus-admin", "libvirt", "kvm", "disk", "shadow", "systemd-journal", "staff", "operators", "backup", "www-data", "users", "nogroup", "nobody", "ssh", "_ssh", "ssl-cert", "input", "video", "render", "lpadmin", "sambashare", "utmp", "tty", "mail", "daemon", "bin", "sys", "sync", "games", "man", "lp", "news", "uucp", "proxy", "list", "irc", "src", "audio", "cdrom", "dialout", "plugdev", "tape", "floppy", "fax", "voice", "kmem", "systemd-network", "systemd-timesync", "messagebus", "polkitd", "systemd-resolve", "systemd-coredump", "sshd", "postfix", "mysql", "postgres", "redis", "nginx", "apache", "samba", "nfsnobody":
		return "privileged"
	}
	return ""
}
func number(v string) (int, bool) {
	n, e := strconv.Atoi(v)
	return n, e == nil && n >= 0 && n <= 4294967294 && strconv.Itoa(n) == v
}
func parse(passwd, groups string) (state, error) {
	var s state
	names := map[string]bool{}
	gids := map[int]Group{}
	for line := range strings.Lines(groups) {
		p := strings.Split(strings.TrimSuffix(line, "\n"), ":")
		if len(p) != 4 || p[0] == "" {
			return state{}, unsafe
		}
		id, ok := number(p[2])
		if !ok {
			return state{}, unsafe
		}
		g := Group{Name: p[0], ID: id, Reason: reason(p[0], id), Members: []string{}}
		if p[3] != "" {
			g.Members = strings.Split(p[3], ",")
		}
		if names[g.Name] || gids[id].Name != "" {
			s.conflict = true
		}
		names[g.Name] = true
		gids[id] = g
		s.Groups = append(s.Groups, g)
	}
	serviceGroups := map[int]bool{}
	users := map[string]bool{}
	ids := map[int]bool{}
	for line := range strings.Lines(passwd) {
		p := strings.Split(strings.TrimSuffix(line, "\n"), ":")
		if len(p) != 7 || p[0] == "" {
			return state{}, unsafe
		}
		id, ok := number(p[2])
		gid, valid := number(p[3])
		if !ok || !valid {
			return state{}, unsafe
		}
		primary := gids[gid]
		u := User{Name: p[0], ID: id, GID: gid, Primary: primary.Name, Extra: []string{}, Reason: reason(p[0], id), Directory: p[5], Shell: p[6]}
		if users[u.Name] || ids[id] || (id == 0) != (u.Name == "root") {
			s.conflict = true
		}
		if !ordinary(id) || u.Name == "qishu" || strings.HasPrefix(u.Name, "qishu-") || u.Name == "root" {
			serviceGroups[gid] = true
		}
		users[u.Name] = true
		ids[id] = true
		if u.Reason == "" && (primary.Name == "" || primary.Reason != "" || p[1] != "x" || u.Directory != "/home/"+u.Name) {
			u.Reason = "unsupported"
		}
		for _, g := range s.Groups {
			if slices.Contains(g.Members, u.Name) {
				if g.ID == gid {
					u.Reason = "unsupported"
					continue
				}
				u.Extra = append(u.Extra, g.Name)
				if g.Reason != "" && u.Reason == "" {
					u.Reason = "privileged"
				}
			}
		}
		s.Users = append(s.Users, u)
	}
	if !ids[0] || gids[0].Name != "root" {
		return state{}, unsafe
	}
	// 服务主组可能使用普通编号或不同名称，按 GID 保护，不能只检查组名。
	for i, g := range s.Groups {
		if serviceGroups[g.ID] && g.Reason == "" {
			s.Groups[i].Reason = "privileged"
			for j, u := range s.Users {
				if u.Reason == "" && (u.GID == g.ID || slices.Contains(u.Extra, g.Name)) {
					s.Users[j].Reason = "privileged"
				}
			}
		}
	}
	return s, nil
}

func trustedDir(path string) error {
	st, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !st.IsDir() || st.Mode()&0022 != 0 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return unsafe
	}
	return nil
}
func readFile(path string) (string, error) {
	st, e := os.Lstat(path)
	if e != nil {
		return "", e
	}
	if !st.Mode().IsRegular() || st.Mode()&0022 != 0 || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Sys().(*syscall.Stat_t).Nlink != 1 || st.Size() > 4<<20 {
		return "", unsafe
	}
	b, e := os.ReadFile(path)
	return string(b), e
}
func (local) read() (state, error) {
	if trustedDir("/etc") != nil {
		return state{}, unsafe
	}
	passwd, e := readFile("/etc/passwd")
	if e != nil {
		return state{}, e
	}
	groups, e := readFile("/etc/group")
	if e != nil {
		return state{}, e
	}
	s, e := parse(passwd, groups)
	if e != nil {
		return state{}, e
	}
	nss, e := readFile("/etc/nsswitch.conf")
	if e != nil {
		return state{}, e
	}
	files := map[string]bool{}
	for line := range strings.Lines(nss) {
		line, _, _ = strings.Cut(line, "#")
		k, v, _ := strings.Cut(line, ":")
		k = strings.TrimSpace(k)
		if k != "passwd" && k != "group" && k != "initgroups" {
			continue
		}
		sources := strings.Join(strings.Fields(v), " ")
		if files[k] || !(sources == "files" || sources == "files systemd") {
			s.conflict = true
		}
		files[k] = true
	}
	if !files["passwd"] || !files["group"] {
		s.conflict = true
	}
	shadow, _ := readFile("/etc/shadow")
	s.loadPasswords(shadow)
	const root = retiredRoot
	retired := ""
	for _, dir := range []string{"/var", "/var/lib"} {
		if trustedDir(dir) != nil {
			return state{}, unsafe
		}
	}
	if e = trustedDir(root); e == nil {
		retired, e = readFile(root + "/retired.json")
		if e != nil {
			return state{}, unsafe
		}
		var data struct {
			Users  []int `json:"user"`
			Groups []int `json:"group"`
		}
		if json.Unmarshal([]byte(retired), &data, json.RejectUnknownMembers(true)) != nil || data.Users == nil || data.Groups == nil {
			return state{}, unsafe
		}
		s.retired = map[string]map[int]bool{"user": {}, "group": {}}
		for kind, ids := range map[string][]int{"user": data.Users, "group": data.Groups} {
			for _, id := range ids {
				if !ordinary(id) {
					return state{}, unsafe
				}
				s.retired[kind][id] = true
			}
		}
	} else if !os.IsNotExist(e) {
		return state{}, unsafe
	}
	if s.conflict {
		for i := range s.Users {
			s.Users[i].Reason = "conflict"
		}
		for i := range s.Groups {
			s.Groups[i].Reason = "conflict"
		}
	}
	s.revision = sha256.Sum256([]byte(passwd + "\x00" + groups + "\x00" + nss + "\x00" + retired + "\x00" + shadow))
	return s, nil
}
func cmd(ctx context.Context, path string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, path, args...)
	c.Env = []string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C"}
	return c
}
func absent(ctx context.Context, kind, key string) bool {
	c := cmd(ctx, "/usr/bin/getent", kind, key)
	e := c.Run()
	return e != nil && c.ProcessState != nil && c.ProcessState.ExitCode() == 2
}
func homeAvailable(name string) bool {
	_, e := os.Lstat("/home/" + name)
	return os.IsNotExist(e) && trustedDir("/home") == nil
}
func (local) check(ctx context.Context, q Request) ([]string, string) {
	if q.Action == "deleteUser" || q.Action == "deleteGroup" {
		return deletionCheck(ctx, q)
	}
	if q.accessAction() {
		return nil, ""
	}
	if q.Action == "membership" {
		if trustedDir("/home") != nil {
			return nil, "unavailable"
		}
		refs, e := tasks.IdentityTimers(ctx, q.Name, strconv.Itoa(q.ID))
		if e != nil {
			return nil, "unavailable"
		}
		return refs, ""
	}
	kind := "group"
	if q.Action == "user" {
		kind = "passwd"
		// 避免新建 Linux 用户时让遗留的同名 Samba 账户重新获得访问权。
		if _, err := os.Lstat("/var/lib/samba/private/passdb.tdb"); !os.IsNotExist(err) {
			records, err := (nativeSamba{}).read(ctx, Request{Name: q.Name})
			if err != nil {
				return nil, "unavailable"
			}
			if records.lookup(q.Name).State != "absent" {
				return nil, "conflict"
			}
		}
		if !homeAvailable(q.Name) {
			return nil, "homeExists"
		}
		groups, e := readFile("/etc/group")
		if e != nil {
			return nil, "unavailable"
		}
		for line := range strings.Lines(groups) {
			p := strings.Split(strings.TrimSpace(line), ":")
			if len(p) != 4 || slices.Contains(strings.Split(p[3], ","), q.Name) {
				return nil, "conflict"
			}
		}
	}
	if !absent(ctx, kind, q.Name) || !absent(ctx, kind, strconv.Itoa(q.ID)) {
		return nil, "occupied"
	}
	return nil, ""
}
func shell(q Request) string {
	if q.Login {
		return "/bin/bash"
	}
	return "/usr/sbin/nologin"
}

// usermod -g 会遍历家目录修改旧组文件。仅在子进程的私有挂载空间内隐藏 /home。
const isolatedEdit = `import ctypes, os, sys
libc = ctypes.CDLL(None)
if libc.mount(None,b"/",None,0x40000|0x4000,None) or libc.mount(b"tmpfs",b"/home",b"tmpfs",0,b"mode=000"):
    sys.exit(1)
os.execv("/usr/sbin/usermod", ["usermod", *sys.argv[1:]])`

func (local) change(ctx context.Context, q Request) error {
	if q.accessAction() {
		return changeAccess(ctx, q)
	}
	id := strconv.Itoa(q.ID)
	switch q.Action {
	case "group":
		return cmd(ctx, "/usr/sbin/groupadd", "-g", id, "--", q.Name).Run()
	case "user":
		if !homeAvailable(q.Name) {
			return unsafe
		}
		args := []string{"-N", "-M", "-u", id, "-g", q.Primary, "-d", "/home/" + q.Name, "-s", shell(q)}
		if q.Home {
			args[1] = "-m"
		}
		if len(q.Extra) > 0 {
			args = append(args, "-G", strings.Join(q.Extra, ","))
		}
		return cmd(ctx, "/usr/sbin/useradd", append(args, "--", q.Name)...).Run()
	case "membership":
		c := cmd(ctx, "/usr/bin/python3", "-I", "-c", isolatedEdit, "-g", q.Primary, "-G", strings.Join(q.Extra, ","), "--", q.Name)
		c.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNS}
		return c.Run()
	}
	return unsafe
}
func (local) verify(q Request, u User) (bool, bool) {
	if u.Name == "" {
		return false, false
	}
	shadow, e := readFile("/etc/shadow")
	locked := false
	if e == nil {
		for line := range strings.Lines(shadow) {
			p := strings.Split(line, ":")
			if len(p) == 9 && p[0] == q.Name {
				locked = strings.HasPrefix(p[1], "!") || strings.HasPrefix(p[1], "*")
			}
		}
	}
	if u.Directory != "/home/"+q.Name {
		return locked, false
	}
	if !q.Home {
		return locked, homeAvailable(q.Name)
	}
	st, e := os.Lstat(u.Directory)
	return locked, e == nil && st.IsDir() && int(st.Sys().(*syscall.Stat_t).Uid) == u.ID && int(st.Sys().(*syscall.Stat_t).Gid) == u.GID
}

// OrdinaryIDs 只允许把目录交给可管理且来源明确的本地身份。
func OrdinaryIDs(user, group string) (uid, gid int, ok bool) {
	s, e := (local{}).read()
	if e != nil || s.conflict {
		return 0, 0, false
	}
	uid, gid = -1, -1
	for _, u := range s.Users {
		if u.Name == user && u.Reason == "" {
			uid = u.ID
		}
	}
	for _, g := range s.Groups {
		if g.Name == group && g.Reason == "" {
			gid = g.ID
		}
	}
	return uid, gid, (user == "" || uid >= 0) && (group == "" || gid >= 0)
}

// ShareProof 同时绑定主组和附加组关系，避免预览后同名换号或授权范围变化。
func ShareProof(names []string) (string, error) {
	s, err := (local{}).read()
	if err != nil || s.conflict {
		return "", unsafe
	}
	known := map[string]bool{}
	for _, u := range s.Users {
		if u.Reason == "" {
			known[u.Name] = true
		}
	}
	for _, g := range s.Groups {
		if g.Reason == "" {
			known["+"+g.Name] = true
		}
	}
	for _, name := range names {
		if !known[name] {
			return "", unsafe
		}
	}
	return string(s.revision[:]), nil
}
