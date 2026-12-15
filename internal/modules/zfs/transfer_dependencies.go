package zfs

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

func transferDatasets(pool, raw string) ([]string, string) {
	var paths []string
	root := false
	for line := range strings.SplitSeq(raw, "\n") {
		a := strings.Split(line, "\t")
		if len(a) != 8 || !inside(a[0], pool) || !guid(a[1]) {
			return nil, "blocked"
		}
		if a[0] == pool {
			root = true
		}
		if a[2] != "filesystem" || a[7] != "-" {
			return nil, "busy"
		}
		if a[3] != "no" {
			return nil, "mounted"
		}
		if a[4] != "off" || a[5] != "off" {
			return nil, "shared"
		}
		if a[6] != "none" {
			if !filepath.IsAbs(a[6]) || filepath.Clean(a[6]) != a[6] || a[6] == "/" {
				return nil, "blocked"
			}
			if slices.Contains(paths, a[6]) {
				return nil, "mounted"
			}
			paths = append(paths, a[6])
		}
	}
	if !root {
		return nil, "blocked"
	}
	return paths, ""
}

// 外部脚本可以动态计算目标，不能通过搜索脚本文本证明与池无关。
func transferDependencies(ctx context.Context, p TransferPool) (string, string) {
	var paths []string
	raw := "no-mount"
	if p.Active {
		var e error
		raw, e = deleteCommand(ctx, zfsTool, "", "list", "-Hpr", "-t", "filesystem,volume", "-o", "name,guid,type,mounted,sharenfs,sharesmb,mountpoint,receive_resume_token", p.Name)
		if e != nil {
			return "", "blocked"
		}
		var code string
		paths, code = transferDatasets(p.Name, raw)
		if code != "" {
			return "", code
		}
	}
	mounts, e := os.ReadFile("/proc/self/mountinfo")
	if e != nil {
		return "", "blocked"
	}
	if code := transferMounts(string(mounts), p, paths); code != "" {
		return "", code
	}
	for _, dir := range []string{"/etc/qishu/tasks", "/etc/exports.d", "/var/lib/samba/usershares"} {
		entries, e := os.ReadDir(dir)
		if e != nil && !os.IsNotExist(e) {
			return "", "blocked"
		}
		if len(entries) > 0 {
			if dir == "/etc/qishu/tasks" {
				return "", "tasks"
			}
			return "", "shared"
		}
	}
	tab, e := os.ReadFile("/etc/exports")
	if e != nil && !os.IsNotExist(e) {
		return "", "blocked"
	}
	for line := range strings.SplitSeq(string(tab), "\n") {
		if strings.TrimSpace(strings.SplitN(line, "#", 2)[0]) != "" {
			return "", "shared"
		}
	}
	var evidence = []string{raw}
	for _, tool := range []string{"/usr/bin/testparm", "/usr/sbin/exportfs"} {
		_, e := os.Stat(tool)
		if os.IsNotExist(e) {
			if tool == "/usr/bin/testparm" {
				if _, err := os.Lstat("/etc/samba/smb.conf"); !os.IsNotExist(err) {
					return "", "blocked"
				}
			}
			if tool == "/usr/sbin/exportfs" {
				if _, err := os.Lstat("/proc/fs/nfsd/exports"); !os.IsNotExist(err) {
					return "", "blocked"
				}
			}
			continue
		}
		args := []string{"-s"}
		out, e := deleteCommand(ctx, tool, "", args...)
		if e != nil {
			return "", "blocked"
		}
		if strings.HasSuffix(tool, "exportfs") && out != "" {
			return "", "shared"
		}
		for line := range strings.SplitSeq(out, "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), " = ")
			if ok && k == "path" && v != "/var/tmp" && v != "/var/lib/samba/printers" {
				return "", "shared"
			}
			if strings.HasPrefix(line, "[") && line != "[global]" && line != "[printers]" && line != "[print$]" && line != "[homes]" {
				return "", "shared"
			}
		}
		evidence = append(evidence, out)
	}
	units, e := deleteCommand(ctx, "/usr/bin/systemctl", "", "list-units", "--no-legend", "--plain", "--all", "--type=service,timer,mount")
	if e != nil || units == "" {
		return "", "blocked"
	}
	backup, timer := false, false
	for line := range strings.SplitSeq(units, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			return "", "blocked"
		}
		switch f[0] {
		case "qishu-backup.timer", "qishu-backup.service":
			backup = true
			timer = timer || f[0] == "qishu-backup.timer"
		case "qishu-web.service", "qishu-helper.service", "qishu-backup-notify.service":
		default:
			if strings.HasPrefix(f[0], "qishu-") || strings.Contains(f[0], "@"+p.Name+".") || strings.HasPrefix(f[0], "zfs-") && f[0] != "zfs-zed.service" && f[2] == "active" && f[3] == "running" {
				return "", "tasks"
			}
		}
	}
	if timer {
		trigger, err := deleteCommand(ctx, "/usr/bin/systemctl", "", "show", "--property=Triggers", "--value", "qishu-backup.timer")
		if err != nil || trigger != "qishu-backup.service" {
			return "", "tasks"
		}
		evidence = append(evidence, trigger)
	}
	if backup {
		// 定时器仍可拉起未运行的服务，单独读取其有效配置。
		cfg, err := deleteCommand(ctx, "/usr/bin/systemctl", "", "show", "--property=LoadState,ExecStart,ExecStartPre,ExecStartPost,ExecStop,ExecStopPost,ExecCondition,Environment,EnvironmentFiles,RootDirectory,RootImage,BindPaths,BindReadOnlyPaths,PassEnvironment,UnsetEnvironment", "qishu-backup.service")
		if err != nil || !independentBackup(cfg, p, paths) {
			return "", "tasks"
		}
		evidence = append(evidence, staticUnit(cfg))
	}
	config, err := deleteCommand(ctx, "/usr/bin/systemctl", "", "show", "--property=Id,ExecStart,ExecStartPre,ExecStartPost,ExecStop,ExecStopPost,ExecCondition,WorkingDirectory,RequiresMountsFor,RootDirectory,What,Where,Environment,Triggers", "*.service", "*.timer", "*.mount")
	if err != nil || config == "" {
		return "", "blocked"
	}
	static := staticUnit(config)
	if referencesPool(static, p, paths) {
		return "", "tasks"
	}
	return fingerprint(append(evidence, static)), ""
}

var mountUnescape = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, "\\")

func transferMounts(mounts string, p TransferPool, paths []string) string {
	if mounts == "" {
		return "blocked"
	}
	for line := range strings.SplitSeq(mounts, "\n") {
		a := strings.Fields(line)
		if len(a) == 0 {
			continue
		}
		if len(a) < 10 {
			return "blocked"
		}
		mount := mountUnescape.Replace(a[4])
		for _, path := range paths {
			if mount == path || strings.HasPrefix(mount, path+"/") {
				return "mounted"
			}
		}
		for i, k := range a {
			if k == "-" && i+2 < len(a) && a[i+1] == "zfs" && inside(mountUnescape.Replace(a[i+2]), p.Name) {
				return "mounted"
			}
		}
	}
	return ""
}

// systemctl 在同一个 ExecStart 属性中附带上次运行的时间、PID 和退出码。
var execRuntime = regexp.MustCompile(` ; ignore_errors=(yes|no) ; start_time=[^}]*\}`)

func staticUnit(raw string) string {
	units := strings.Split(raw, "\n\n")
	for i, u := range units {
		lines := strings.Split(u, "\n")
		for j, line := range lines {
			if strings.HasPrefix(line, "Exec") {
				lines[j] = execRuntime.ReplaceAllString(line, " ; ignore_errors=$1 }")
			}
		}
		units[i] = strings.Join(lines, "\n")
	}
	slices.Sort(units)
	return strings.Join(units, "\n\n")
}

func referencesPool(config string, p TransferPool, paths []string) bool {
	ref := regexp.MustCompile(`(^|[^a-zA-Z0-9_.:-])(` + regexp.QuoteMeta(p.Name) + "|" + regexp.QuoteMeta(p.ID) + `)([^a-zA-Z0-9_.:-]|$)`)
	for line := range strings.SplitSeq(config, "\n") {
		_, value, _ := strings.Cut(line, "=")
		if ref.MatchString(value) {
			return true
		}
		for _, path := range paths {
			if strings.Contains(value, path) {
				return true
			}
		}
	}
	return false
}

func independentBackup(cfg string, p TransferPool, paths []string) bool {
	fields := map[string]string{}
	for line := range strings.SplitSeq(staticUnit(cfg), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return false
		}
		switch k {
		case "LoadState", "ExecStart", "Environment":
			fields[k] = v
		default:
			if v != "" {
				return false
			}
		}
	}
	if fields["LoadState"] != "loaded" || fields["ExecStart"] != "{ path=/usr/local/bin/qishu ; argv[]=/usr/local/bin/qishu backup-run ; ignore_errors=no }" {
		return false
	}
	dir := ""
	for _, item := range strings.Fields(fields["Environment"]) {
		if v, ok := strings.CutPrefix(item, "QISHU_BACKUP_DIR="); ok {
			if dir != "" {
				return false
			}
			dir = v
		}
	}
	// 离线候选的挂载点尚不可见，不能推断自定义目录独立。
	if dir != "/var/backups/qishu" || referencesPool(staticUnit(cfg), p, paths) {
		return false
	}
	for _, path := range paths {
		if strings.HasPrefix(path, dir+"/") {
			return false
		}
	}
	return true
}
