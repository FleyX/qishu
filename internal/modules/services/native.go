package services

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"qishu/internal/modules/tasks"
)

func systemctl(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", append([]string{"--system", "--no-pager", "--no-ask-password", "--plain", "--no-legend", "--full"}, args...)...)
	cmd.Env = []string{"LC_ALL=C", "SYSTEMD_COLORS=0", "PATH=/usr/sbin:/usr/bin"}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err = cmd.Start(); err != nil {
		return "", err
	}
	b, err := io.ReadAll(io.LimitReader(pipe, 2<<20))
	if err != nil || len(b) >= 2<<20 {
		cancel()
		_ = cmd.Wait()
		return "", errors.New("output unavailable")
	}
	return string(b), cmd.Wait()
}

func (m *Manager) list(ctx context.Context) Result {
	units := map[string]Unit{}
	r := Result{Code: "ok"}
	success := false
	for _, cmd := range []string{"list-unit-files", "list-units"} {
		out, err := m.run(ctx, cmd, "--type=service", "--all")
		if err != nil {
			r.Code = "partial"
			continue
		}
		success = true
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if line == "" {
				continue
			}
			f := strings.Fields(line)
			if len(f) < 2 || !strings.HasSuffix(f[0], ".service") {
				r.Code = "partial"
				continue
			}
			u, exists := units[f[0]]
			if !exists {
				u = Unit{f[0], "unknown", "unknown", "unknown"}
			}
			if cmd == "list-unit-files" {
				u.Boot = f[1]
			} else if len(f) >= 4 {
				u.Active = f[2]
				u.Sub = f[3]
			} else {
				r.Code = "partial"
			}
			units[u.Name] = u
		}
	}
	if !success {
		return Result{Code: "unavailable"}
	}
	for _, u := range units {
		if r.Code == "ok" && u.Boot != "alias" && u.Active == "unknown" {
			u.Active = "inactive"
			u.Sub = "unloaded"
		}
		r.Units = append(r.Units, u)
	}
	slices.SortFunc(r.Units, func(a, b Unit) int { return strings.Compare(a.Name, b.Name) })
	return r
}

func inspect(ctx context.Context, name string) (evidence, error) {
	keys := append(strings.Fields("Id Names LoadState ActiveState SubState UnitFileState NeedDaemonReload FragmentPath DropInPaths Job InvocationID StateChangeTimestampMonotonic CanStart CanStop CanReload ReloadResult FailureAction SuccessAction JobTimeoutAction"), links...)
	raw, err := systemctl(ctx, "show", "--all", "--property="+strings.Join(keys, ","), "--", name)
	if err != nil {
		return nil, err
	}
	p := evidence{}
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok && slices.Contains(keys, k) {
			p[k] = v
		}
	}
	for _, k := range keys {
		if _, ok := p[k]; !ok && k != "ReloadResult" {
			return nil, fmt.Errorf("missing %s", k)
		}
	}
	for _, k := range links {
		v := strings.Fields(p[k])
		slices.Sort(v)
		p[k] = strings.Join(v, " ")
	}
	path := p["FragmentPath"]
	if (path != "/etc/systemd/system/"+name && path != "/usr/lib/systemd/system/"+name) || p["DropInPaths"] != "" {
		return p, nil
	}
	info, b, ok := trustedFile(path, 0)
	if !ok {
		return p, nil
	}
	timer := strings.TrimSuffix(name, ".service") + ".timer"
	if tasks.ValidName.MatchString(timer) && path == unitDir+"/"+name && p["Id"] == name && p["LoadState"] == "loaded" && p["NeedDaemonReload"] == "no" && strings.HasPrefix(string(b), "# Managed by Qishu\n[Service]\nType=oneshot\n") {
		if _, data, ok := trustedFile(unitDir+"/"+timer, 0); ok && strings.HasPrefix(string(data), "# Managed by Qishu\n# ") {
			raw, err := systemctl(ctx, "show", "--all", "--property=Id,Unit,FragmentPath,DropInPaths,NeedDaemonReload,LoadState", "--", timer)
			if err == nil && matchesTimer(raw, timer, name) {
				p["task"] = "yes"
			}
		}
	}
	for _, key := range []string{"FailureAction", "SuccessAction", "JobTimeoutAction"} {
		if p[key] != "none" {
			return p, nil
		}
	}
	p["proof"] = fmt.Sprintf("%d/%d/%d/%x", info.Sys().(*syscall.Stat_t).Dev, info.Sys().(*syscall.Stat_t).Ino, info.ModTime().UnixNano(), sha256.Sum256(b))
	// Also 和 Alias 可让开机变更波及其他单元，只接受单一安装目标。
	if simpleInstall(string(b)) && simpleBoot(name, path, p["UnitFileState"]) {
		p["install"] = "yes"
	}
	return p, nil
}

// disable 会移除额外的手工链接，发现非标准关系或同名 SysV 脚本时保留原配置。
func simpleBoot(name, fragment, boot string) bool {
	if _, err := os.Lstat("/etc/init.d/" + strings.TrimSuffix(name, ".service")); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	return trustedParents(unitDir, 0) && bootLinks(unitDir, name, fragment, boot, 0)
}

func bootLinks(root, name, fragment, boot string, uid uint32) bool {
	found := false
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && !trustedDir(path, uid) {
			return errors.New("unsafe directory")
		}
		if d.Type()&os.ModeSymlink == 0 {
			return nil
		}
		if path == root+"/multi-user.target.wants" {
			return errors.New("redirected wants directory")
		}
		target, err := os.Readlink(path)
		if err != nil {
			return err
		}
		if d.Name() != name && filepath.Base(target) != name {
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil {
				return err
			}
			if resolved != fragment && filepath.Base(resolved) != name {
				return nil
			}
		}
		if path != root+"/multi-user.target.wants/"+name || target != fragment {
			return errors.New("unexpected link")
		}
		found = true
		return nil
	})
	return err == nil && (found && boot == "enabled" || !found && boot == "disabled")
}

const unitDir = "/etc/systemd/system"

func matchesTimer(raw, timer, name string) bool {
	expected := map[string]string{"Id": timer, "Unit": name, "FragmentPath": unitDir + "/" + timer, "DropInPaths": "", "NeedDaemonReload": "no", "LoadState": "loaded"}
	for line := range strings.SplitSeq(strings.TrimSuffix(raw, "\n"), "\n") {
		k, v, ok := strings.Cut(line, "=")
		want, exists := expected[k]
		if !ok || !exists || v != want {
			return false
		}
		delete(expected, k)
	}
	return len(expected) == 0
}

func trustedDir(path string, uid uint32) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir() && info.Mode().Perm()&022 == 0 && info.Sys().(*syscall.Stat_t).Uid == uid
}

// 从根目录逐级排除可替换的父目录，先固定 inode，再读取同一普通文件。
func trustedParents(path string, uid uint32) bool {
	dir := "/"
	for part := range strings.SplitSeq(filepath.Dir(path), "/") {
		dir = filepath.Join(dir, part)
		if !trustedDir(dir, uid) {
			return false
		}
	}
	return true
}

func trustedFile(path string, uid uint32) (os.FileInfo, []byte, bool) {
	if !trustedParents(path, uid) {
		return nil, nil, false
	}
	return pinnedFile(path, uid)
}

func pinnedFile(path string, uid uint32) (os.FileInfo, []byte, bool) {
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return nil, nil, false
	}
	pin := os.NewFile(uintptr(fd), path)
	defer pin.Close()
	info, err := pin.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 || info.Mode().Perm()&022 != 0 {
		return nil, nil, false
	}
	st := info.Sys().(*syscall.Stat_t)
	if st.Uid != uid || st.Nlink != 1 {
		return nil, nil, false
	}
	f, err := os.Open(fmt.Sprintf("/proc/self/fd/%d", fd))
	if err != nil {
		return nil, nil, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil || int64(len(b)) != info.Size() {
		return nil, nil, false
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, current) || current.Sys().(*syscall.Stat_t).Ctim != st.Ctim {
		return nil, nil, false
	}
	return info, b, true
}

func simpleInstall(body string) bool {
	before, after, ok := strings.Cut(body, "\n[Install]\n")
	return ok && strings.TrimSpace(after) == "WantedBy=multi-user.target" && !strings.Contains(before, "Install") && !strings.ContainsAny(before, "\\\x00") && !strings.Contains(before, ".include")
}
