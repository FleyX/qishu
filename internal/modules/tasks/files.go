package tasks

import (
	"encoding/json"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const units = "/etc/systemd/system/"
const scripts = "/etc/qishu/tasks"
const header = "# Managed by Qishu\n"

type files map[string]string

func safe(path string, dir bool) bool {
	st, e := os.Lstat(path)
	if e != nil || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Mode()&0022 != 0 {
		return false
	}
	for _, attr := range []string{"system.posix_acl_access", "system.posix_acl_default"} {
		if _, e := unix.Getxattr(path, attr, nil); e != unix.ENODATA && e != unix.ENOTSUP {
			return false
		}
	}
	if strings.HasPrefix(path, scripts+"/") && st.Mode().Perm() != 0600 {
		return false
	}
	if dir {
		return st.IsDir()
	}
	return st.Mode().IsRegular() && st.Sys().(*syscall.Stat_t).Nlink == 1 && st.Size() <= 65536
}
func trusted(path string) bool {
	if path == "/" {
		return safe(path, true)
	}
	return trusted(filepath.Dir(path)) && safe(path, true)
}
func readFile(path string) (string, bool) {
	if !trusted(filepath.Dir(path)) || !safe(path, false) {
		return "", false
	}
	b, e := os.ReadFile(path)
	return string(b), e == nil
}
func absent(path string) bool   { _, e := os.Lstat(path); return os.IsNotExist(e) }
func (d Draft) service() string { return strings.TrimSuffix(d.Name, ".timer") + ".service" }
func (d Draft) path() string {
	if d.Reference != "" {
		return d.Reference
	}
	return scripts + "/" + d.Name + "-" + hash(d.Script) + ".sh"
}
func (d Draft) render(identity string) files {
	uid, gid, _ := strings.Cut(identity, ":")
	schedule := "OnCalendar=" + d.Calendar
	if d.Boot != 0 {
		schedule = fmt.Sprintf("OnBootSec=%ds", d.Boot)
	}
	meta := d
	meta.Script = ""
	meta.Revision = ""
	b, _ := json.Marshal(meta)
	timer := header + "# " + string(b) + "\n[Timer]\n" + schedule + fmt.Sprintf("\nAccuracySec=1s\nPersistent=%t\n[Install]\nWantedBy=timers.target\n", d.Persistent)
	path := d.path()
	source := ""
	if d.Reference == "" {
		source = "LoadCredential=script:" + path + "\n"
		path = "%d/script"
	}
	service := header + "[Service]\nType=oneshot\nUser=" + uid + "\nGroup=" + gid + "\nNoNewPrivileges=yes\n" + source + d.commands(path)
	return files{units + d.Name: timer, units + d.service(): service}
}
func external(path string) (string, bool) {
	if !pathPattern.MatchString(path) || len(path) > 240 {
		return "", false
	}
	data, ok := readFile(path)
	if !ok || strings.TrimSpace(data) == "" || strings.ContainsRune(data, 0) {
		return "", false
	}
	for p := path; p != "/"; p = filepath.Dir(p) {
		st, e := os.Lstat(p)
		if e != nil || p == path && st.Mode()&4 == 0 || p != path && st.Mode()&1 == 0 {
			return "", false
		}
	}
	return hash(data), true
}
func readDraft(name string, users map[string]string) (Draft, string) {
	return loadDraft(name, users, true, readFile)
}

func loadDraft(name string, users map[string]string, allowExternal bool, read func(string) (string, bool)) (Draft, string) {
	var d Draft
	t, ok := read(units + name)
	if !ok {
		return Draft{}, "timer_changed"
	}
	meta, _, _ := strings.Cut(strings.TrimPrefix(t, header+"# "), "\n")
	if json.Unmarshal([]byte(meta), &d) != nil || d.Name != name || !d.validPolicy() {
		return Draft{}, "timer_changed"
	}
	// 总览不读取外部引用，脚本可能位于休眠池。
	if !allowExternal && (d.Reference != "" || d.Source != "") {
		return Draft{}, "external"
	}
	if d.Source != "" && !importTarget(d.Source, name) {
		return Draft{}, "timer_changed"
	}
	if users[d.User] == "" {
		return Draft{}, "identity"
	}
	if t != d.render(users[d.User])[units+name] {
		return Draft{}, "timer_changed"
	}
	s, ok := read(units + d.service())
	if !ok {
		return Draft{}, "service_changed"
	}
	var ext string
	if d.Reference == "" {
		_, rest, _ := strings.Cut(s, "LoadCredential=script:"+scripts+"/"+name+"-")
		digest, _, _ := strings.Cut(rest, ".sh\n")
		if len(digest) != 64 || strings.Contains(digest, "/") {
			return Draft{}, "service_changed"
		}
		d.Script, ok = read(scripts + "/" + name + "-" + digest + ".sh")
		if hash(d.Script) != digest {
			ok = false
		}
	} else {
		ext, ok = external(d.Reference)
	}
	want := d.render(users[d.User])
	if !ok {
		return Draft{}, "script_changed"
	}
	if s != want[units+d.service()] {
		return Draft{}, "service_changed"
	}
	if !validHistory(d) {
		return Draft{}, "script_changed"
	}
	if !allowExternal {
		return d, ""
	}
	d.Revision = revision(d, users[d.User], ext+scriptIdentity(d))
	return d, ""
}

// 临时文件与目标同目录。交换后检查旧文件，避免检查与发布间覆盖外部写入。
func replace(path, old, next string) bool {
	return writeFile(path, old, next, nil)
}

func writeFile(path, old, next string, staged *os.FileInfo) bool {
	tmp, e := os.CreateTemp(filepath.Dir(path), ".qishu-*")
	if e != nil {
		return false
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.Remove(tmp.Name())
		}
	}()
	_, e = tmp.WriteString(next)
	if e == nil && strings.HasPrefix(path, units) {
		e = tmp.Chmod(0644)
	}
	if e == nil {
		e = tmp.Sync()
	}
	if e == nil && staged != nil && old == "" {
		// 保留原描述符直至改名完成，避免把目标路径上后来替换的文件记为本次创建。
		if unix.Renameat2(unix.AT_FDCWD, tmp.Name(), unix.AT_FDCWD, path, unix.RENAME_NOREPLACE) != nil {
			tmp.Close()
			return false
		}
		cleanup = false
		*staged, _ = tmp.Stat()
		if tmp.Close() != nil {
			*staged = nil
		}
		return true
	}
	if tmp.Close() != nil || e != nil {
		return false
	}
	if old == "" {
		return unix.Renameat2(unix.AT_FDCWD, tmp.Name(), unix.AT_FDCWD, path, unix.RENAME_NOREPLACE) == nil
	}
	swap := func() bool {
		return unix.Renameat2(unix.AT_FDCWD, tmp.Name(), unix.AT_FDCWD, path, unix.RENAME_EXCHANGE) == nil
	}
	if !swap() {
		return false
	}
	if v, ok := readFile(tmp.Name()); !ok || v != old {
		cleanup = swap()
		return false
	}
	return true
}

// 清单只读公开单元中的来源名，绝不读取脚本或服务命令。
func importOrigin(name string) string {
	if !ValidName.MatchString(name) || !strings.HasPrefix(name, "qishu-import_") {
		return ""
	}
	body, ok := readFile(units + name)
	meta, _, _ := strings.Cut(strings.TrimPrefix(body, header+"# "), "\n")
	var d struct{ Source string }
	if ok && json.Unmarshal([]byte(meta), &d) == nil && importTarget(d.Source, name) {
		return d.Source
	}
	return ""
}
