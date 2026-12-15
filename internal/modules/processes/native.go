package processes

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"
)

type Row struct {
	valid bool
	CPU   *float64 `json:"cpu,omitempty"`
	RSS   int64    `json:"rss"`
	*Detail
}
type Detail struct {
	PID      int    `json:"pid"`
	Parent   int    `json:"parent"`
	Start    int64  `json:"start"`
	Name     string `json:"name"`
	User     string `json:"user"`
	UID      int    `json:"uid"`
	Group    string `json:"group"`
	Identity string `json:"identity"`
	Allowed  bool   `json:"allowed"`
}

func users() map[int]string {
	b, _ := os.ReadFile("/etc/passwd")
	names := map[int]string{}
	for line := range strings.SplitSeq(string(b), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) != 7 {
			continue
		}
		uid, e := strconv.Atoi(fields[2])
		if e != nil {
			continue
		}
		if _, exists := names[uid]; exists {
			names[uid] = ""
		} else {
			names[uid] = fields[0]
		}
	}
	return names
}

var session = regexp.MustCompile(`^0::/user\.slice/user-([0-9]+)\.slice/session-[0-9]+\.scope$`)
var protected = regexp.MustCompile(`(?i)^(qishu|ssh|systemd|dbus|login|agetty|sudo|su$|polkit|smb|nfs|rpc|network)`)

func sample(root string, pid int, names map[int]string, uptime float64, admin bool) Row {
	dir := root + "/" + strconv.Itoa(pid) + "/"
	b, _ := os.ReadFile(dir + "stat")
	s := string(b)
	prefix := strconv.Itoa(pid) + " ("
	end := strings.LastIndex(s, ") ")
	if !strings.HasPrefix(s, prefix) || end < len(prefix) {
		return Row{}
	}
	f := strings.Fields(s[end+2:])
	if len(f) < 22 {
		return Row{}
	}
	var values [7]int64
	for i, k := range []int{1, 3, 6, 11, 12, 19, 21} {
		n, err := strconv.ParseInt(f[k], 10, 64)
		if err != nil || n < 0 {
			return Row{}
		}
		values[i] = n
	}
	parent, sid, flags, u, k, start, pages := values[0], values[1], values[2], values[3], values[4], values[5], values[6]
	r := Row{valid: true, RSS: pages * int64(os.Getpagesize())}
	// Debian 的 procfs 按 USER_HZ=100 返回累计时钟，单核满载计为 100%。
	if elapsed := uptime*100 - float64(start); elapsed > 0 {
		cpu := 100 * (float64(u) + float64(k)) / elapsed
		r.CPU = &cpu
	}
	if !admin {
		return r
	}
	status, _ := os.ReadFile(dir + "status")
	var ids [4]int
	line, ok := strings.CutPrefix(string(status), "Uid:")
	if !ok {
		_, line, ok = strings.Cut(string(status), "\nUid:")
	}
	if n, _ := fmt.Sscan(line, &ids[0], &ids[1], &ids[2], &ids[3]); !ok || n != 4 {
		return Row{}
	}
	uid := ids[0]
	cg, _ := os.ReadFile(dir + "cgroup")
	d := &Detail{PID: pid, Parent: int(parent), Start: start, Name: s[len(prefix):end], User: names[uid], UID: uid, Group: strings.TrimSuffix(string(cg), "\n")}
	r.Detail = d
	// comm 允许为空，按字节截断也可能切断 UTF-8。缺少可靠名称时仅显示资源和其余身份。
	if !utf8.ValidString(d.Name) || strings.TrimSpace(d.Name) == "" {
		d.Name = ""
	}
	if d.Name == "" || !utf8.ValidString(d.User) || !utf8.ValidString(d.Group) {
		return r
	}
	match := session.FindStringSubmatch(d.Group)
	// 仅允许普通登录会话，不接受系统服务、用户服务、容器或无法确认归属的进程。
	const kernelThread = 0x200000
	if pid <= 1 || parent <= 1 || sid <= 0 || sid == int64(pid) || flags&kernelThread != 0 || f[0] == "Z" || start == 0 {
		return r
	}
	if uid < 1000 || uid > 60000 || ids != [4]int{uid, uid, uid, uid} || d.User == "" || strings.HasPrefix(d.User, "qishu") {
		return r
	}
	if !strings.Contains(string(status), "\nCapPrm:\t0000000000000000\n") || protected.MatchString(d.Name) || match == nil || match[1] != strconv.Itoa(uid) {
		return r
	}
	exe, err := os.Stat(dir + "exe")
	if err != nil {
		return r
	}
	proc, err := os.Stat(dir)
	if err != nil {
		return r
	}
	st := exe.Sys().(*syscall.Stat_t)
	d.Identity = fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%#v/%d/%d/%d/%d", *d, st.Dev, st.Ino, sid, proc.Sys().(*syscall.Stat_t).Ino)))
	d.Allowed = true
	return r
}

func list(ctx context.Context, root string, names map[int]string) Result {
	entries, err := os.ReadDir(root)
	if err != nil {
		return Result{Code: "unavailable"}
	}
	b, _ := os.ReadFile(root + "/uptime")
	var uptime float64
	fmt.Sscan(string(b), &uptime)
	admin := names != nil
	out := Result{Code: "ok"}
	size := 0
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 || !e.IsDir() {
			continue
		}
		if ctx.Err() != nil {
			return Result{Code: "unavailable"}
		}
		r := sample(root, pid, names, uptime, admin)
		if r.CPU == nil || admin && (r.Detail == nil || r.Name == "" || r.Group == "" || r.User == "") {
			out.Code = "partial"
		}
		if !r.valid {
			continue
		}
		raw, err := json.Marshal(r)
		if err != nil {
			out.Code = "partial"
			continue
		}
		size += len(raw) + 1
		if size > 250<<10 {
			out.Code = "partial"
			break
		}
		out.Rows = append(out.Rows, r)
	}
	if len(out.Rows) == 0 && out.Code == "partial" {
		return Result{Code: "unavailable"}
	}
	return out
}
