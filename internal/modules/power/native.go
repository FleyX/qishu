package power

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"qishu/internal/modules/remotes"
	"qishu/internal/modules/tasks"
	"qishu/internal/modules/zfs"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

func Native() *Manager {
	return &Manager{schedule: nativeScheduler(), identity: identity, inspect: inspect, execute: execute}
}
func identity() (string, string) {
	h, e := os.Hostname()
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if e != nil || err != nil || len(strings.TrimSpace(string(b))) != 36 {
		return "", ""
	}
	return h, fmt.Sprintf("%x", sha256.Sum256(b))
}
func execute(ctx context.Context, action string) string {
	if action != "poweroff" && action != "reboot" {
		return "failed"
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", "--no-ask-password", "--no-block", action)
	if cmd.Start() != nil {
		return "failed"
	}
	if cmd.Wait() != nil {
		return "unknown"
	}
	return "accepted"
}

func output(ctx context.Context, path string, args ...string) []byte {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = []string{"LC_ALL=C", "SYSTEMD_COLORS=0"}
	pipe, e := cmd.StdoutPipe()
	if e != nil || cmd.Start() != nil {
		return nil
	}
	b, e := io.ReadAll(io.LimitReader(pipe, 2<<20))
	pipe.Close()
	if cmd.Wait() != nil || e != nil || len(b) >= 2<<20 {
		return nil
	}
	return b
}

func rows(items []string) *[]string {
	if items == nil {
		items = []string{}
	}
	sort.Strings(items)
	return &items
}
func inspect(ctx context.Context) Impact {
	a := Impact{"users": nil, "smb": nil, "nfs": nil, "tasks": nil, "backup": nil, "replica": nil, "storage": nil, "scan": nil}
	a["processes"] = storageProcesses(ctx, "/proc")
	a["users"] = sessions(output(ctx, "/usr/bin/loginctl", "list-sessions", "--json=short", "--no-pager"))
	var smb struct {
		Connections map[string]struct {
			Service   string
			SessionID json.RawMessage `json:"session_id"`
			Machine   string
			Connected string `json:"connected_at"`
		} `json:"tcons"`
	}
	if json.Unmarshal(output(ctx, "/usr/bin/smbstatus", "--json"), &smb) == nil && smb.Connections != nil {
		var items []string
		valid := true
		for id, c := range smb.Connections {
			if id == "" || c.Service == "" || len(c.SessionID) == 0 || string(c.SessionID) == "null" || c.Connected == "" {
				valid = false
				break
			}
			items = append(items, fmt.Sprint(id, " ", c.Service, " ", c.Machine, " ", string(c.SessionID), " ", c.Connected))
		}
		if valid {
			a["smb"] = rows(items)
		}
	}
	// NFSv4 客户端目录不能证明无状态的 NFSv3 空闲。
	if clients, e := os.ReadDir("/proc/fs/nfsd/clients"); e == nil {
		var items []string
		for _, c := range clients {
			items = append(items, c.Name())
		}
		if versions, err := os.ReadFile("/proc/fs/nfsd/versions"); err == nil && strings.Contains(string(versions), "+4") && !strings.Contains(string(versions), "+3") && !strings.Contains(string(versions), "+2") {
			a["nfs"] = rows(items)
		} else {
			a["nfs4"] = rows(items)
		}
	}
	units(a, tasks.ProtectionPlans(ctx, remotes.CloudSchedule), output(ctx, "/usr/bin/systemctl", "show", "--all", "--no-pager", "--property=Id,ActiveState,TriggeredBy,InvocationID", "*.service"))
	if pools, e := zfs.New("native")(ctx); e == nil && pools.Available {
		var scans []string
		known := true
		for _, p := range pools.Items {
			s := p.Scan
			if s == nil || s.State == "UNKNOWN" || s.Revision == "" {
				known = false
				continue
			}
			if !s.Idle() {
				scans = append(scans, fmt.Sprintf("%s %s %s %d %s", p.Name, s.Kind, s.State, s.Started, s.GUID))
			}
		}
		if known {
			a["scan"] = rows(scans)
		} else if len(scans) > 0 {
			a["activeScans"] = rows(scans)
		}
	}
	// 只有内核未加载服务模块，或 Samba 服务未运行且没有守护进程时，才能断定该来源没有活动。
	if _, err := os.Stat("/sys/module/kernel"); err == nil {
		if _, err := os.Stat("/sys/module/nfsd"); os.IsNotExist(err) && a["nfs"] == nil && a["nfs4"] == nil {
			a["nfs"] = rows(nil)
		}
		if _, err := os.Stat("/sys/module/zfs"); os.IsNotExist(err) && a["scan"] == nil && a["activeScans"] == nil {
			a["scan"] = rows(nil)
		}
	}
	if a["smb"] == nil && strings.TrimSpace(string(output(ctx, "/usr/bin/systemctl", "show", "smbd.service", "--property=ActiveState", "--value"))) == "inactive" && noSMB(ctx) {
		a["smb"] = rows(nil)
	}
	return a
}

func noSMB(ctx context.Context) bool {
	entries, e := os.ReadDir("/proc")
	if e != nil {
		return false
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return false
		}
		if _, e := strconv.Atoi(entry.Name()); e != nil {
			continue
		}
		b, e := os.ReadFile("/proc/" + entry.Name() + "/comm")
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || strings.HasPrefix(string(b), "smbd") || strings.HasPrefix(string(b), "samba") {
			return false
		}
	}
	return true
}
func units(a Impact, plans tasks.ProtectionEvidence, b []byte) {
	kinds := map[string]string{}
	for _, p := range plans.Plans {
		kinds[strings.TrimSuffix(p.Timer, ".timer")+".service"] = p.Kind
	}
	if len(b) == 0 {
		return
	}
	var tasks, backup, replica, storage []string
	for _, block := range strings.Split(strings.TrimSpace(string(b)), "\n\n") {
		p := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			k, v, ok := strings.Cut(line, "=")
			if _, duplicate := p[k]; !ok || duplicate {
				return
			}
			p[k] = v
		}
		name, state := p["Id"], p["ActiveState"]
		// --all 会显式输出空属性，缺字段不能证明服务未被定时器触发。
		_, triggered := p["TriggeredBy"]
		_, invoked := p["InvocationID"]
		if !strings.HasSuffix(name, ".service") || state == "" || !triggered || !invoked {
			return
		}
		if state == "inactive" || state == "failed" || name == "qishu-web.service" || name == "qishu-helper.service" {
			continue
		}
		if !strings.HasPrefix(name, "qishu-") && !strings.Contains(p["TriggeredBy"], ".timer") {
			continue
		}
		if !invocation.MatchString(p["InvocationID"]) {
			return
		}
		item := name + " " + state + " " + p["InvocationID"]
		tasks = append(tasks, item)
		switch {
		case kinds[name] == "local", kinds[name] == "push", kinds[name] == "pull", kinds[name] == "drill", strings.HasPrefix(name, "qishu-replica_"), strings.HasPrefix(name, "qishu-drill_"):
			replica = append(replica, item)
		case kinds[name] == "snapshot", strings.HasPrefix(name, "qishu-snap_"), strings.HasPrefix(name, "qishu-scrub_"):
			storage = append(storage, item)
		case kinds[name] == "cloud", strings.HasPrefix(name, "qishu-cloud-"):
			backup = append(backup, item)
		}
	}
	a["tasks"] = rows(tasks)
	// 原生服务列表独立于计划分类。计划不全时保留已识别项，不能断言任一类别为空。
	for _, group := range []struct {
		key, detected string
		items         []string
	}{
		{"backup", "activeBackup", backup}, {"replica", "activeReplica", replica}, {"storage", "activeStorage", storage},
	} {
		if !plans.Partial {
			a[group.key] = rows(group.items)
			continue
		}
		a[group.key] = nil
		if len(group.items) > 0 {
			a[group.detected] = rows(group.items)
		}
	}
}

var invocation = regexp.MustCompile("^[a-f0-9]{32}$")

// 空闲时长持续变化，不能作为会话身份。
func sessions(b []byte) *[]string {
	var list []struct {
		Session, User string
		UID           *uint64
	}
	if json.Unmarshal(b, &list) != nil || list == nil {
		return nil
	}
	var users []string
	for _, s := range list {
		if s.Session == "" || s.User == "" || s.UID == nil {
			return nil
		}
		users = append(users, fmt.Sprintf("%s (%d) · %s", s.User, *s.UID, s.Session))
	}
	return rows(users)
}

// 仅展示相关进程名、PID 和启动时刻，不读取可能含凭据的命令行。
func storageProcesses(ctx context.Context, root string) *[]string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var items []string
	for _, e := range entries {
		if ctx.Err() != nil {
			return nil
		}
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		b, err := os.ReadFile(root + "/" + e.Name() + "/stat")
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil
		}
		stat := string(b)
		end := strings.LastIndex(stat, ") ")
		if end < len(e.Name())+2 {
			return nil
		}
		name := stat[len(e.Name())+2 : end]
		switch name {
		case "zfs", "zpool", "rclone", "rsync", "smartctl", "e2fsck", "xfs_repair", "btrfs", "dd", "restic", "borg":
			fields := strings.Fields(stat[end+2:])
			if len(fields) < 20 {
				return nil
			}
			items = append(items, name+" #"+e.Name()+" · "+fields[19])
		}
	}
	return rows(items)
}
