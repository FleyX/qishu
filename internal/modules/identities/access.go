package identities

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"os"
	"qishu/internal/modules/shares"
	"qishu/internal/modules/tasks"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const retiredRoot = "/var/lib/qishu-identities"

func (q Request) accessAction() bool {
	switch q.Action {
	case "lockPassword", "unlockPassword", "resetPassword", "enableLogin", "disableLogin", "deleteUser", "deleteGroup":
		return true
	}
	return false
}

func validPassword(p string) bool {
	return len(p) >= 8 && len(p) <= 128 && utf8.ValidString(p) && !strings.ContainsAny(p, "\x00:\r\n")
}

// 单独区分未设密码与锁定的已有密码，避免解锁后留下空密码。
func passwordState(p string) string {
	switch {
	case p == "":
		return "empty"
	case p == "!" || p == "!!" || strings.HasPrefix(p, "*") || strings.HasPrefix(p, "!*"):
		return "unset"
	case strings.HasPrefix(p, "!$"):
		return "locked"
	case strings.HasPrefix(p, "$"):
		return "set"
	default:
		return "unknown"
	}
}

func (s *state) loadPasswords(shadow string) {
	states := map[string]string{}
	s.passwords = map[string][32]byte{}
	for line := range strings.Lines(shadow) {
		p := strings.Split(line, ":")
		if len(p) != 9 || states[p[0]] != "" {
			states[p[0]] = "unknown"
			continue
		}
		states[p[0]] = passwordState(p[1])
		s.passwords[p[0]] = sha256.Sum256([]byte(p[1]))
	}
	for i, u := range s.Users {
		s.Users[i].PasswordState = states[u.Name]
		if states[u.Name] == "" {
			s.Users[i].PasswordState = "unknown"
		}
	}
}

func (s state) accessPlan(q Request) Result {
	r := Result{Code: "preview", ID: q.ID}
	if q.Action == "deleteGroup" {
		for _, g := range s.Groups {
			if g.Name != q.Name || g.ID != q.ID {
				continue
			}
			if g.Reason != "" {
				return Result{Code: "protected"}
			}
			if len(g.Members) > 0 || slices.ContainsFunc(s.Users, func(u User) bool { return u.GID == g.ID }) {
				return Result{Code: "members"}
			}
			return r
		}
		return Result{Code: "conflict"}
	}
	for _, u := range s.Users {
		if !u.matches(q) {
			continue
		}
		if u.Reason != "" {
			return Result{Code: "protected"}
		}
		switch q.Action {
		case "deleteUser":
			// Debian 的 userdel 可能一并移除同名组，不能把两项删除合成一次确认。
			if slices.ContainsFunc(s.Groups, func(g Group) bool { return g.Name == q.Name }) {
				return Result{Code: "sameGroup"}
			}
			if u.PasswordState != "" && u.PasswordState != "unknown" {
				return r
			}
		case "enableLogin":
			if u.Shell == "/usr/sbin/nologin" || u.Shell == "/bin/false" || u.Shell == "/sbin/nologin" {
				return r
			}
		case "disableLogin":
			if u.Shell == "/bin/bash" || u.Shell == "/bin/sh" {
				return r
			}
		case "lockPassword":
			if u.PasswordState == "set" {
				return r
			}
		case "unlockPassword":
			if u.PasswordState == "locked" {
				return r
			}
		case "resetPassword":
			if u.PasswordState != "" && u.PasswordState != "unknown" {
				return r
			}
		}
	}
	return Result{Code: "conflict"}
}

func sambaAbsent(ctx context.Context, name string) bool {
	b, e := cmd(ctx, "/usr/bin/pdbedit", "-L").Output()
	if e != nil {
		return false
	}
	for line := range strings.Lines(string(b)) {
		n, _, ok := strings.Cut(line, ":")
		if !ok || strings.EqualFold(n, name) {
			return false
		}
	}
	return true
}

// 自定义删除钩子能在系统工具外另行移除数据，无法由无 -r 参数推断安全性。
func safeRemovalHooks(kind string) bool {
	for _, stage := range []string{"pre", "post"} {
		path := "/etc/shadow-maint/" + kind + "-" + stage + ".d"
		entries, e := os.ReadDir(path)
		if len(entries) > 0 || (e != nil && !os.IsNotExist(e)) {
			return false
		}
	}
	if kind == "userdel" {
		defs, e := readFile("/etc/login.defs")
		if e != nil {
			return false
		}
		for line := range strings.Lines(defs) {
			if fields := strings.Fields(line); len(fields) > 0 && fields[0] == "USERDEL_CMD" {
				return false
			}
		}
	}
	return true
}
func deletionCheck(ctx context.Context, q Request) ([]string, string) {
	kind := "userdel"
	if q.Action == "deleteGroup" {
		kind = "groupdel"
	}
	if !safeRemovalHooks(kind) {
		return nil, "unverified"
	}
	timers := tasks.IdentityTimers
	if q.Action == "deleteGroup" {
		timers = tasks.GroupTimers
	}
	names, e := timers(ctx, q.Name, strconv.Itoa(q.ID))
	if e != nil {
		return nil, "unverified"
	}
	if len(names) > 0 {
		return names, "taskInUse"
	}
	if q.Action == "deleteUser" && !sambaAbsent(ctx, q.Name) {
		return nil, "sambaCheck"
	}
	return nil, shareProblem(q, shares.Native().References(ctx))
}
func shareProblem(q Request, refs shares.References) string {
	names, ids := refs.Users, refs.UIDs
	if q.Action == "deleteGroup" {
		names, ids = refs.Groups, refs.GIDs
	}
	if slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, q.Name) }) || slices.Contains(ids, uint32(q.ID)) {
		return "shareInUse"
	}
	if !refs.Complete {
		return "unverified"
	}
	return ""
}

// 删除前先持久化保留编号。若命令失败，多保留一个编号也比误分配安全。
func reserve(root string, retired map[string]map[int]bool, kind string, id int) error {
	if err := os.Mkdir(root, 0700); err == nil {
		parent, e := os.Open(root + "/..")
		if e != nil {
			return e
		}
		defer parent.Close()
		if e = parent.Sync(); e != nil {
			return e
		}
	} else if !os.IsExist(err) {
		return err
	}
	data := map[string][]int{"user": {}, "group": {}}
	for k, ids := range retired {
		for n := range ids {
			data[k] = append(data[k], n)
		}
	}
	if !retired[kind][id] {
		data[kind] = append(data[kind], id)
	}
	for _, ids := range data {
		slices.Sort(ids)
	}
	b, e := json.Marshal(data)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(root, ".retired-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	if e = os.Rename(f.Name(), root+"/retired.json"); e != nil {
		return e
	}
	d, e := os.Open(root)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}

func changeAccess(ctx context.Context, q Request) error {
	switch q.Action {
	case "lockPassword", "unlockPassword":
		flag := "-l"
		if q.Action == "unlockPassword" {
			flag = "-u"
		}
		return cmd(ctx, "/usr/bin/passwd", flag, "--", q.Name).Run()
	case "resetPassword":
		c := cmd(ctx, "/usr/sbin/chpasswd")
		c.Stdin = strings.NewReader(q.Name + ":" + q.LinuxPassword + "\n")
		return c.Run()
	case "enableLogin", "disableLogin":
		return cmd(ctx, "/usr/sbin/usermod", "-s", shell(Request{Login: q.Action == "enableLogin"}), "--", q.Name).Run()
	case "deleteUser", "deleteGroup":
		s, e := (local{}).read()
		if e != nil || s.conflict || s.accessPlan(q).Code != "preview" {
			return unsafe
		}
		kind, path := "user", "/usr/sbin/userdel"
		if q.Action == "deleteGroup" {
			kind, path = "group", "/usr/sbin/groupdel"
		}
		if e = reserve(retiredRoot, s.retired, kind, q.ID); e != nil {
			return e
		}
		return cmd(ctx, path, "--", q.Name).Run()
	}
	return unsafe
}

func accessOutcome(q Request, r Result, s state, before [32]byte, err error) Result {
	switch q.Action {
	case "deleteGroup":
		r.check("retired", s.retired["group"][q.ID])
		r.check("removed", !slices.ContainsFunc(s.Groups, func(g Group) bool { return g.Name == q.Name || g.ID == q.ID }))
	case "deleteUser":
		r.check("retired", s.retired["user"][q.ID])
		r.check("removed", !slices.ContainsFunc(s.Users, func(u User) bool { return u.Name == q.Name || u.ID == q.ID }) && !slices.ContainsFunc(s.Groups, func(g Group) bool { return slices.Contains(g.Members, q.Name) }))
	default:
		i := slices.IndexFunc(s.Users, func(u User) bool { return u.matches(q) })
		if i < 0 {
			return Result{Code: "unknown"}
		}
		u := s.Users[i]
		switch q.Action {
		case "enableLogin", "disableLogin":
			r.check("shell", u.Shell == shell(Request{Login: q.Action == "enableLogin"}))
		default:
			if u.PasswordState == "unknown" {
				return Result{Code: "unknown"}
			}
			if q.Action == "lockPassword" {
				r.check("locked", u.PasswordState == "locked")
			} else {
				r.check("unlocked", u.PasswordState == "set")
			}
			if q.Action == "resetPassword" {
				r.check("changed", s.passwords[q.Name] != before)
			}
		}
	}
	return r.finish(err)
}
