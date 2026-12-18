package environment

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

type Software struct {
	Name     string   `json:"name"`
	Category string   `json:"category"`
	Features []string `json:"features"`
	State    string   `json:"state"`
	Version  string   `json:"version,omitempty"`
	Checks   []Check  `json:"checks,omitempty"`
}
type Check struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	State string `json:"state"`
}

// 按 Debian 二进制包归并。命令使用业务代码实际访问的位置，模块只核对文件，不导入执行。
type requirement struct{ name, category, features, commands, modules, kernel, services string }

var requirements = []requirement{
	{"systemd", "base", "panel timers calendar logs services power mounts pools snapshots replication cloud scrub backup datasets", "bin/systemctl bin/systemd-run bin/systemd-analyze bin/journalctl bin/busctl bin/loginctl", "", "", "systemd-journald.service systemd-logind.service"},
	{"bsdutils", "optional", "backupNotify", "bin/wall", "", "", ""},
	{"dash", "optional", "timers snapshots scrub replication cloud", "bin/sh", "", "", ""},
	{"coreutils", "optional", "timers", "bin/sleep bin/timeout", "", "", ""},
	{"python3-minimal", "optional", "packages accounts sambaUsers snapshots replication ssh cloud scrub drills", "bin/python3", "", "", ""},
	{"python3", "optional", "packages accounts sambaUsers snapshots replication ssh cloud scrub drills", "", "", "", ""},
	{"python3-apt", "optional", "packages", "", "python3/dist-packages/apt/__init__.py python3/dist-packages/apt_pkg.cpython-313-ARCH.so", "", ""},
	{"sqv", "optional", "packages", "bin/sqv", "", "", ""},
	{"debian-archive-keyring", "optional", "packages", "", "", "", ""},
	{"apt", "optional", "packages", "bin/apt-get lib/apt/apt-helper", "", "", ""},
	{"dpkg", "optional", "packages diagnostics", "bin/dpkg-query bin/dpkg", "", "", ""},
	{"iproute2", "optional", "network ports", "sbin/ip bin/ss", "", "", ""},
	{"libc-bin", "optional", "accounts", "bin/getent", "", "", ""},
	{"passwd", "optional", "accounts", "bin/passwd sbin/chpasswd sbin/useradd sbin/usermod sbin/userdel sbin/groupadd sbin/groupdel", "", "", ""},
	{"bash", "optional", "accounts", "bin/bash", "", "", ""},
	{"login", "optional", "accounts cloud", "sbin/nologin", "", "", ""},
	{"util-linux", "optional", "mounts initialize replace pools", "sbin/blkid sbin/wipefs", "", "", ""},
	{"mount", "optional", "mounts drills", "bin/mount bin/umount", "", "ext4 xfs", ""},
	{"smartmontools", "optional", "smart temperature alerts", "sbin/smartctl", "", "", ""},
	{"zfsutils-linux", "optional", "pools datasets volumes scrub replace snapshots replication drills shadow encryption permissions alerts power files", "sbin/zpool sbin/zfs sbin/zdb", "", "zfs", ""},
	{"samba", "optional", "smb sambaUsers power shadow", "sbin/smbd bin/smbstatus", "ARCH/samba/vfs/shadow_copy2.so", "", "smbd.service"},
	{"samba-common-bin", "optional", "smb shadow pools", "bin/testparm bin/smbcontrol", "", "", ""},
	{"smbclient", "optional", "smb shadow", "bin/smbclient", "", "", ""},
	{"python3-samba", "optional", "sambaUsers", "", "python3/dist-packages/samba/credentials.cpython-313-ARCH.so python3/dist-packages/samba/dcerpc/samr.cpython-313-ARCH.so python3/dist-packages/samba/samba3/param.cpython-313-ARCH.so python3/dist-packages/samba/samba3/passdb.cpython-313-ARCH.so", "", ""},
	{"nfs-kernel-server", "optional", "nfs pools power", "sbin/exportfs sbin/rpc.nfsd", "", "nfsd", "nfs-server.service"},
	{"openssh-client", "optional", "ssh replication", "bin/ssh bin/ssh-keygen", "", "", ""},
	{"rclone", "optional", "cloud", "bin/rclone", "", "", ""},
}

type packageInfo struct{ state, version string }
type host struct {
	root     string
	packages map[string]packageInfo
	services map[string]string
	kernel   map[string]string
}

func (h host) inventory(mock bool) []Software {
	var rows []Software
	for _, r := range requirements {
		row := Software{Name: r.name, Category: r.category, Features: strings.Fields(r.features), State: "ok"}
		p, found := h.packages[r.name]
		if !found {
			p.state = "unknown"
			if h.packages["dpkg"].state == "ok" {
				p.state = "missing"
			}
		}
		if mock {
			p = packageInfo{state: "ok"}
		}
		row.Version = p.version
		row.Checks = []Check{{"package", r.name, p.state}}
		add := func(kind, name, state string) {
			if mock {
				state = "ok"
			}
			if state == "" {
				state = "unknown"
			}
			row.Checks = append(row.Checks, Check{kind, name, state})
		}
		for _, path := range strings.Fields(r.commands) {
			state := ""
			if !mock {
				state = h.file("usr/"+path, true)
			}
			add("command", "/usr/"+path, state)
		}
		for _, path := range strings.Fields(r.modules) {
			arch := map[string]string{"amd64": "x86_64-linux-gnu", "arm64": "aarch64-linux-gnu"}[runtime.GOARCH]
			state := ""
			if !mock && (arch != "" || !strings.Contains(path, "ARCH")) {
				state = h.file("usr/lib/"+strings.ReplaceAll(path, "ARCH", arch), false)
			}
			add("module", moduleName(path), state)
		}
		for _, k := range strings.Fields(r.kernel) {
			add("kernel", k, h.kernel[k])
		}
		for _, u := range strings.Fields(r.services) {
			add("service", u, h.services[u])
		}
		row.State = summary(row.Checks)
		rows = append(rows, row)
	}
	return rows
}

func moduleName(path string) string {
	if strings.HasSuffix(path, "/__init__.py") {
		return filepath.Base(filepath.Dir(path))
	}
	name, _, _ := strings.Cut(filepath.Base(path), ".")
	return name
}

func summary(checks []Check) string {
	state := checks[0].State
	for _, c := range checks[1:] {
		if state == "missing" {
			if (c.Kind == "command" || c.Kind == "module") && c.State != "missing" {
				if c.State == "unknown" {
					return "unknown"
				}
				return "broken"
			}
			continue
		}
		if state == "broken" || checks[0].State == "unknown" {
			continue
		}
		switch c.State {
		case "missing", "broken":
			state = "broken"
		case "unknown":
			state = "unknown"
		case "inactive":
			if state == "ok" {
				state = "inactive"
			}
		}
	}
	return state
}

func (h host) file(path string, command bool) string {
	f, err := open(h.root, path, command)
	// Debian 的固定别名只接受已知目标。其他链接和跨挂载路径仍然未知。
	if errors.Is(err, unix.ELOOP) {
		target := map[string]string{"usr/bin/sh": "dash", "usr/bin/python3": "python3.13", "usr/sbin/ip": "../bin/ip"}[path]
		if target != "" {
			dir, e := open(h.root, filepath.Dir(path), false)
			if e != nil {
				return "unknown"
			}
			defer dir.Close()
			var buf [128]byte
			n, e := unix.Readlinkat(int(dir.Fd()), filepath.Base(path), buf[:])
			if e == nil && string(buf[:n]) == target {
				f, err = open(h.root, filepath.Join(filepath.Dir(path), target), command)
			}
		}
	}
	if err == nil {
		defer f.Close()
		info, e := f.Stat()
		if e == nil && info.Mode().IsRegular() {
			return "ok"
		}
	}
	if command && errors.Is(err, os.ErrInvalid) {
		// 普通文件明确缺少执行位，和无权遍历、链接不明分开。
		if plain, e := open(h.root, path, false); e == nil {
			defer plain.Close()
			if info, e := plain.Stat(); e == nil && info.Mode().IsRegular() && info.Mode()&0111 == 0 {
				return "broken"
			}
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		if command {
			parent, e := open(h.root, filepath.Dir(path), false)
			if e != nil {
				return "unknown"
			}
			parent.Close()
		}
		return "missing"
	}
	return "unknown"
}

func query(ctx context.Context, bin string, args ...string) string {
	f, err := tool("/", "usr/bin/"+bin)
	if err != nil {
		return ""
	}
	defer f.Close()
	cmd := exec.CommandContext(ctx, "/usr/bin/"+bin, args...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin"}
	cmd.WaitDelay = 100 * time.Millisecond
	// 数据库解析警告可能意味着清单不完整，不能据此认定未安装。
	var warnings strings.Builder
	cmd.Stderr = &warnings
	out, err := cmd.Output()
	if err != nil || warnings.Len() != 0 {
		return ""
	}
	return string(out)
}

func packageList(data string) map[string]packageInfo {
	result := map[string]packageInfo{}
	for line := range strings.Lines(data) {
		fields := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if len(fields) != 3 || fields[0] == "" {
			return nil
		}
		name, status, version := fields[0], strings.Fields(fields[1]), fields[2]
		p := packageInfo{state: "unknown"}
		if len(status) == 3 && (status[0] == "install" || status[0] == "hold" || status[0] == "deinstall" || status[0] == "purge" || status[0] == "unknown") {
			switch {
			case status[1] == "reinstreq":
				p.state = "broken"
			case status[1] != "ok":
				p.state = "unknown"
			case status[2] == "installed":
				p = packageInfo{"ok", version}
			case status[2] == "not-installed" || status[2] == "config-files":
				p.state = "missing"
			case status[2] == "half-installed" || status[2] == "unpacked" || status[2] == "half-configured" || strings.HasPrefix(status[2], "triggers-"):
				p.state = "broken"
			}
		}
		if _, duplicate := result[name]; duplicate {
			p = packageInfo{state: "unknown"}
		}
		result[name] = p
	}
	return result
}

func serviceState(data string) string {
	fields := map[string]string{}
	for line := range strings.Lines(data) {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		fields[k] = v
	}
	switch fields["LoadState"] {
	case "masked":
		return "inactive"
	case "not-found", "error", "bad-setting":
		return "broken"
	case "loaded":
		switch fields["ActiveState"] {
		case "active":
			return "ok"
		case "inactive":
			return "inactive"
		case "failed":
			return "broken"
		}
	}
	return "unknown"
}

func readIndex(root, path string) string {
	f, err := open(root, path, false)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 8<<20))
	if err != nil || len(b) >= 8<<20 {
		return ""
	}
	return string(b)
}

func kernelSupport(root string) map[string]string {
	states := map[string]string{}
	for _, name := range strings.Fields(readIndex(root, "proc/filesystems")) {
		states[name] = "ok"
	}
	var u unix.Utsname
	if unix.Uname(&u) != nil {
		return states
	}
	release := unix.ByteSliceToString(u.Release[:])
	config := readIndex(root, "boot/config-"+release)
	for key, name := range map[string]string{"EXT4_FS": "ext4", "XFS_FS": "xfs", "NFSD": "nfsd"} {
		if states[name] == "" && strings.Contains(config, "# CONFIG_"+key+" is not set\n") {
			states[name] = "broken"
		}
	}
	dir := "usr/lib/modules/" + release + "/"
	index := readIndex(root, dir+"modules.dep")
	for line := range strings.Lines(index) {
		path, _, ok := strings.Cut(line, ":")
		if !ok || !filepath.IsLocal(path) {
			continue
		}
		name, _, ok := strings.Cut(filepath.Base(path), ".ko")
		if ok && states[name] == "" && (name == "zfs" || name == "nfsd" || name == "ext4" || name == "xfs") {
			states[name] = (host{root: root}).file(dir+path, false)
			if states[name] == "ok" {
				states[name] = "inactive"
			}
		}
	}
	return states
}

func nativeSoftware(ctx context.Context) []Software {
	child, cancel := context.WithTimeout(ctx, time.Second)
	data := query(child, "dpkg-query", "-W", "-f=${Package}\t${Status}\t${Version}\n")
	cancel()
	h := host{"/", packageList(data), map[string]string{}, kernelSupport("/")}
	for _, r := range requirements {
		for _, unit := range strings.Fields(r.services) {
			check, stop := context.WithTimeout(ctx, 350*time.Millisecond)
			h.services[unit] = serviceState(query(check, "systemctl", "show", "--property=LoadState,ActiveState", unit))
			stop()
		}
	}
	return h.inventory(false)
}
