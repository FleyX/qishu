// Package packages 求解并核验 Debian 更新。
package packages

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

//go:embed preview.py
var script string

type Request struct {
	Action string   `json:"action"`
	Names  []string `json:"names"`
}
type Row struct {
	Name      string `json:"name"`
	Current   string `json:"current"`
	Target    string `json:"target"`
	Kind      string `json:"kind"`
	Download  int64  `json:"download"`
	Space     int64  `json:"space"`
	Held      bool   `json:"held"`
	Downgrade bool   `json:"downgrade"`
}
type Report struct {
	Conflicts []string `json:"conflicts,omitempty"`
	Digest    string   `json:"digest"`
	Services  []string `json:"services"`
	Updates   []Row    `json:"updates"`
	Changes   []Row    `json:"changes"`
}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]+:[a-z0-9][a-z0-9-]*$`)

var dependencyPackages = map[string]string{
	"zfs": "zfsutils-linux", "smb": "samba", "nfs": "nfs-kernel-server", "rclone": "rclone", "smart": "smartmontools",
}

func (r Request) Feature() string {
	if r.Action != "install" {
		return ""
	}
	for _, name := range r.Names {
		if dependencyPackages[name] == "" {
			return ""
		}
	}
	names := slices.Clone(r.Names)
	slices.Sort(names)
	return strings.Join(slices.Compact(names), ",")
}

func (r Request) Valid() bool {
	if r.Action == "install" {
		return r.Feature() != ""
	}
	if r.Action == "refresh" || r.Action == "all" {
		return len(r.Names) == 0
	}
	if r.Action != "selected" || len(r.Names) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, name := range r.Names {
		if seen[name] || len(name) > 256 || !namePattern.MatchString(name) {
			return false
		}
		seen[name] = true
	}
	return true
}

func Preview(ctx context.Context, r Request) (Report, error) {
	var report Report
	if !r.Valid() || os.Geteuid() == 0 {
		return report, errors.New("invalid preview")
	}
	dir, err := os.MkdirTemp("", "qishu-apt-")
	if err != nil {
		return report, err
	}
	defer os.RemoveAll(dir)
	input, err := json.Marshal(r)
	if err != nil {
		return report, err
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-B", "-c", script)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C.UTF-8", "HOME=" + dir, "TMPDIR=" + dir}
	cmd.Stdin = bytes.NewReader(input)
	return runPreview(cmd)
}

const maxOutput = 8 << 20

var errOutputLimit = errors.New("preview output too large")

// 仅将约定的退出状态提供给页面，禁止转发命令输出或本机路径。
func InstallReason(err error) string {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		switch exit.ExitCode() {
		case 11:
			return "source"
		case 12:
			return "present"
		case 17:
			return "conflict"
		case 18:
			return "tools"
		case 16:
			return "check"
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return "tools"
	}
	if errors.Is(err, os.ErrPermission) {
		return "check"
	}
	return "apt"
}

func runPreview(cmd *exec.Cmd) (Report, error) {
	out, err := boundedOutput(cmd)
	if err != nil {
		if InstallReason(err) == "conflict" {
			var names []string
			if json.Unmarshal(out, &names) == nil && len(names) == 2 && namePattern.MatchString(names[0]) && namePattern.MatchString(names[1]) {
				return Report{Conflicts: names}, err
			}
		}
		return Report{}, err
	}
	var report Report
	if err = json.Unmarshal(out, &report, json.RejectUnknownMembers(true)); err != nil {
		return Report{}, err
	}
	return report, nil
}

func boundedOutput(cmd *exec.Cmd) ([]byte, error) {
	// 超时一起结束 APT 下载进程，避免继续写临时目录。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	out, err := io.ReadAll(io.LimitReader(stdout, maxOutput+1))
	if len(out) > maxOutput {
		err = errOutputLimit
	}
	if err != nil {
		_ = cmd.Cancel()
		_ = cmd.Wait()
		return nil, err
	}
	return out, cmd.Wait()
}

// DependencyPackage 供安装后复核复用授权时的映射。
func DependencyPackage(feature string) string { return dependencyPackages[feature] }
