package disks

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

const units = "/etc/systemd/system/"
const wants = units + "local-fs.target.wants/"

var mountDirs = []string{units, "/run/systemd/system/", "/usr/lib/systemd/system/"}

const marker = "trusted.qishu.mount"

func unitName(path string) string {
	return strings.NewReplacer("-", `\x2d`, "/", "-").Replace(strings.TrimPrefix(path, "/")) + ".mount"
}
func (v Volume) source() string { return "/dev/disk/by-uuid/" + v.id }
func (v Volume) content(path string) string {
	// 引导时再次检查目录，避免启用后新增内容被遮挡。
	conditions := ""
	for p := path; p != "/"; p = filepath.Dir(p) {
		conditions += "ConditionPathIsSymbolicLink=!" + p + "\n"
	}
	conditions += "ConditionPathIsDirectory=" + path + "\nConditionDirectoryNotEmpty=!" + path + "\n"
	return fmt.Sprintf("[Unit]\nDescription=Qishu %s\nBefore=local-fs.target\n%s\n[Mount]\nWhat=%s\nWhere=%s\nType=%s\nOptions=nodev,nosuid\n", v.Fingerprint, conditions, v.source(), path, v.Type)
}
func (v Volume) references(src string) bool {
	if src == "UUID="+v.id || src == v.source() || src == "/dev/"+v.Device {
		return true
	}
	for _, key := range []string{"LABEL", "PARTLABEL", "PARTUUID"} {
		if val, ok := strings.CutPrefix(src, key+"="); ok {
			src = "/dev/disk/by-" + strings.ToLower(key) + "/" + val
		}
	}
	if !strings.HasPrefix(src, "/dev/") {
		return false
	}
	p, e := filepath.EvalSymlinks(src)
	return e == nil && p == "/dev/"+v.Device
}

// 将两个目录项的身份一起封存，内容相同但链接被重建时也不得接管。
func seal(name, data string) string {
	file, e := os.Lstat(units + name)
	if e != nil {
		return ""
	}
	link, e := os.Lstat(wants + name)
	if e != nil || link.Mode()&os.ModeSymlink == 0 {
		return ""
	}
	a, b := file.Sys().(*syscall.Stat_t), link.Sys().(*syscall.Stat_t)
	if b.Uid != 0 || b.Nlink != 1 {
		return ""
	}
	return fingerprint(fmt.Sprintf("%s %d %d %d %d %v", data, a.Dev, a.Ino, b.Dev, b.Ino, b.Ctim))
}

func (v Volume) owned(name, path, data string) bool {
	if !validTarget(path) || unitName(path) != name || data != v.content(path) {
		return false
	}
	st, e := os.Lstat(units + name)
	if e != nil || st.Mode() != 0600 || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Sys().(*syscall.Stat_t).Nlink != 1 {
		return false
	}
	link, e := os.Readlink(wants + name)
	if e != nil || link != "../"+name {
		return false
	}
	if _, err := syscall.Getxattr(units+name, "system.posix_acl_access", nil); err != syscall.ENODATA {
		return false
	}
	var buf [64]byte
	n, e := syscall.Getxattr(units+name, marker, buf[:])
	return e == nil && n == 64 && string(buf[:]) == seal(name, data)
}
func (v *Volume) config(tab string) {
	v.Boot = "none"
	for line := range strings.SplitSeq(tab, "\n") {
		a := strings.Fields(strings.SplitN(line, "#", 2)[0])
		if len(a) == 0 {
			continue
		}
		if len(a) < 4 {
			v.Boot = "unknown"
			return
		}
		if v.references(a[0]) {
			v.Boot = "external"
			v.Target = a[1]
			return
		}
	}
	for _, dir := range mountDirs {
		entries, e := os.ReadDir(dir)
		if e != nil {
			if os.IsNotExist(e) && dir != units {
				continue
			}
			v.Boot = "unknown"
			return
		}
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasSuffix(name, ".mount") {
				continue
			}
			st, e := os.Lstat(dir + name)
			if e != nil || !st.Mode().IsRegular() || st.Size() > 65536 {
				v.Boot = "unknown"
				return
			}
			b, e := os.ReadFile(dir + name)
			if e != nil {
				v.Boot = "unknown"
				return
			}
			data := string(b)
			source := ""
			for line := range strings.SplitSeq(data, "\n") {
				key, value, ok := strings.Cut(line, "=")
				if ok && strings.TrimSpace(key) == "What" {
					if source != "" {
						v.Boot = "unknown"
						return
					}
					source = strings.TrimSpace(value)
				}
			}
			if source == "" || strings.HasSuffix(source, "\\") {
				v.Boot = "unknown"
				return
			}
			if !v.references(source) {
				continue
			}
			path := property(data, "Where")
			if dir != units || v.Boot != "none" || !v.owned(name, path, data) {
				v.Boot = "external"
				v.Target = path
				return
			}
			v.Boot = "owned"
			v.Target = path
		}
	}
}
func absent(p string) bool { _, err := os.Lstat(p); return os.IsNotExist(err) }

// systemd 用未转义的连字符分隔路径，父子单元即使尚未启动也会在开机时冲突。
func relatedUnit(name, other string) bool {
	base := strings.TrimSuffix(name, ".mount")
	stem := strings.TrimSuffix(strings.TrimSuffix(other, ".automount"), ".mount")
	return stem != other && (strings.HasPrefix(base, stem+"-") || strings.HasPrefix(stem, base+"-"))
}
func (v Volume) available(ctx context.Context, path, tab string, removing bool) bool {
	if !safeDir("/etc") || !safeDir("/etc/systemd") || !safeDir(filepath.Clean(units)) {
		return false
	}
	name := unitName(path)
	if !removing {
		for _, dir := range mountDirs {
			entries, e := os.ReadDir(dir)
			if e != nil && !os.IsNotExist(e) {
				return false
			}
			for _, entry := range entries {
				if relatedUnit(name, entry.Name()) {
					return false
				}
			}
		}
		for line := range strings.SplitSeq(tab, "\n") {
			a := strings.Fields(strings.SplitN(line, "#", 2)[0])
			if len(a) > 1 && (overlaps(filepath.Clean(a[1]), path) || strings.Contains(a[1], "\\")) {
				return false
			}
		}
	}
	if v.Boot == "none" && (!absent(units+name) || !absent(wants+name)) {
		return false
	}
	for _, suffix := range []string{".mount", ".automount"} {
		n := strings.TrimSuffix(name, ".mount") + suffix
		b, err := exec.CommandContext(ctx, "/usr/bin/systemctl", "show", "--all", "--property=FragmentPath,DropInPaths,RequiredBy,BoundBy,LoadState,WantedBy", n).Output()
		if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 4 && property(string(b), "LoadState") == "not-found" {
			err = nil
		}
		if err != nil || !v.dependencies(n, name, suffix, string(b)) {
			return false
		}
	}
	return true
}

func (v Volume) dependencies(n, name, suffix, data string) bool {
	fragment := property(data, "FragmentPath")
	state := property(data, "LoadState")
	for _, key := range []string{"FragmentPath", "DropInPaths", "RequiredBy", "BoundBy", "WantedBy"} {
		if !strings.Contains("\n"+data, "\n"+key+"=") {
			return false
		}
	}
	for _, unit := range strings.Fields(property(data, "WantedBy")) {
		if unit != "local-fs.target" || v.Boot != "owned" {
			return false
		}
	}
	if (state != "loaded" && state != "not-found") || (suffix == ".automount" && state != "not-found") || property(data, "DropInPaths") != "" || property(data, "RequiredBy") != "" || property(data, "BoundBy") != "" || fragment != "" && (n != name || v.Boot != "owned" || fragment != units+name) {
		return false
	}
	return true
}

// 从不重写已有单元。两步间中断时残留物按外部配置处理，不尝试回滚。
func (v Volume) persist(ctx context.Context, q MountRequest) error {
	name := unitName(q.Path)
	if q.Action == "enable" {
		if e := os.Mkdir(filepath.Clean(wants), 0755); e != nil && !os.IsExist(e) {
			return e
		}
		if !safeDir(filepath.Clean(wants)) {
			return os.ErrPermission
		}
		f, e := os.CreateTemp(units, ".qishu-mount-")
		if e != nil {
			return e
		}
		defer os.Remove(f.Name())
		defer f.Close()
		data := v.content(q.Path)
		if _, e = f.WriteString(data); e != nil {
			return e
		}
		if _, err := syscall.Getxattr(f.Name(), "system.posix_acl_access", nil); err != syscall.ENODATA {
			return os.ErrPermission
		}
		if e = syscall.Setxattr(f.Name(), marker, []byte("pending"), 0); e != nil {
			return e
		}
		if e = f.Sync(); e != nil {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e = os.Link(f.Name(), units+name); e != nil {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e = os.Symlink("../"+name, wants+name); e != nil {
			return e
		}
		stamp := seal(name, data)
		if stamp == "" {
			return os.ErrPermission
		}
		if e = syscall.Setxattr(f.Name(), marker, []byte(stamp), 0); e != nil {
			return e
		}
		return f.Sync()
	}
	if !safeDir(filepath.Clean(wants)) {
		return os.ErrPermission
	}
	b, e := os.ReadFile(units + name)
	if e != nil || !v.owned(name, q.Path, string(b)) {
		return os.ErrPermission
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if e = os.Remove(wants + name); e != nil {
		return e
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return os.Remove(units + name)
}
