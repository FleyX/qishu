package packages

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type Frame struct {
	Action string
	Owner  string
	Query  Request
	Digest string
	Target string
	Ticket string
}

type Actual struct {
	Name    string `json:"name"`
	Target  string `json:"target"`
	Version string `json:"version"`
	Status  string `json:"status"`
}

type Result struct {
	Feature        string   `json:"feature,omitempty"`
	Code           string   `json:"code"`
	Ticket         string   `json:"ticket,omitempty"`
	ID             string   `json:"id,omitempty"`
	Reason         string   `json:"reason,omitempty"`
	Reboot         string   `json:"reboot,omitempty"`
	Rows           []Actual `json:"rows,omitempty"`
	RecordedReboot string   `json:"recordedReboot,omitempty"`
	evidence       bootEvidence
	Started        int64 `json:"started,omitempty"`
}

var hashPattern = regexp.MustCompile("^[a-f0-9]{64}$")
var versionPattern = regexp.MustCompile("^[a-zA-Z0-9.+:~-]+$")

func (q Request) requiredPackages() map[string]bool {
	required := map[string]bool{}
	if q.Action == "install" {
		for _, name := range q.Names {
			required[dependencyPackages[name]] = true
		}
	}
	return required
}

func (f Frame) Valid() bool {
	if !hashPattern.MatchString(f.Owner) {
		return false
	}
	if f.Action == "status" {
		return f.Query.Action == "" && len(f.Query.Names) == 0 && f.Target == "" && f.Digest == "" && f.Ticket == ""
	}
	if !f.Query.Valid() || f.Query.Action == "refresh" || !hashPattern.MatchString(f.Digest) || len(f.Target) > 32768 {
		return false
	}
	required := f.Query.requiredPackages()
	for _, item := range strings.Split(f.Target, ",") {
		n, v, _ := strings.Cut(item, "=")
		name, _, _ := strings.Cut(n, ":")
		delete(required, name)
		if !namePattern.MatchString(n) || !versionPattern.MatchString(v) {
			return false
		}
	}
	if len(required) != 0 {
		return false
	}
	return f.Action == "prepare" && f.Ticket == "" || f.Action == "upgrade" && len(f.Ticket) == 26
}

func (r Report) Target(q Request) string {
	if !q.Valid() {
		return ""
	}
	required := q.requiredPackages()
	var items []string
	for _, p := range r.Changes {
		if q.Action == "install" {
			if p.Current != "" || (p.Kind != "regular" && p.Kind != "security") {
				return ""
			}
			name, _, _ := strings.Cut(p.Name, ":")
			delete(required, name)
		}
		if (q.Action == "selected" && p.Current != "" && !slices.Contains(q.Names, p.Name)) || p.Held || p.Downgrade || p.Target == "" || strings.HasPrefix(p.Name, "qishu:") {
			return ""
		}
		items = append(items, p.Name+"="+p.Target)
	}
	if len(required) != 0 {
		return ""
	}
	return strings.Join(items, ",")
}

type Manager struct {
	mu      sync.Mutex
	grant   Frame
	expires time.Time
	latest  Result
}

const journal = "/var/lib/qishu-package-upgrade.json"

func (m *Manager) Apply(ctx context.Context, f Frame) Result {
	m.mu.Lock()
	defer m.mu.Unlock()
	denied := Result{Code: "unavailable"}
	if ctx.Err() != nil || !f.Valid() {
		return denied
	}
	if f.Action == "status" {
		if m.latest.Code == "" {
			last, err := readJournal(journal)
			if errors.Is(err, os.ErrNotExist) {
				return Result{Code: "empty"}
			}
			if err != nil {
				return denied
			}
			if last.Code == "running" {
				last.Code = "unknown"
				last.Reason = "interrupted"
			}
			m.latest = last
		}
		if m.latest.Reason == "interrupted" {
			result := verify(m.latest, "interrupted")
			result.RecordedReboot = m.latest.Reboot
			if rebootMarker() == nil {
				result.Reboot = "yes"
			}
			return result
		}
		if m.latest.Code == "running" {
			return m.latest
		}
		return reviewReboot(m.latest, currentBoot(), verify, rebootMarker)
	}
	if m.latest.Code == "running" {
		return Result{Code: "busy"}
	}
	if f.Action == "prepare" {
		f.Ticket = rand.Text()
		f.Action = "upgrade"
		m.grant = f
		m.expires = time.Now().Add(2 * time.Minute)
		return Result{Code: "ready", Ticket: f.Ticket}
	}
	g := m.grant
	if g.Owner != f.Owner || g.Ticket != f.Ticket || g.Target != f.Target || g.Digest != f.Digest || g.Query.Action != f.Query.Action || !slices.Equal(g.Query.Names, f.Query.Names) || !time.Now().Before(m.expires) {
		return denied
	}
	m.grant = Frame{}
	r := Result{Feature: f.Query.Feature(), Code: "running", ID: rand.Text(), Started: time.Now().UnixMilli()}
	for _, item := range strings.Split(f.Target, ",") {
		n, v, _ := strings.Cut(item, "=")
		r.Rows = append(r.Rows, Actual{Name: n, Target: v})
	}
	authorized := func() bool {
		deadline, ok := ctx.Deadline()
		now := time.Now()
		return ctx.Err() == nil && (!ok || now.Before(deadline)) && now.Before(m.expires)
	}
	if !save(journal, r, authorized) || !authorized() {
		// 目录同步时可能已经超时，丢弃缓存，以磁盘上的意图为准复查。
		m.latest = Result{}
		return denied
	}
	m.latest = r
	go func() {
		reason := install(f, func(stage string) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.latest.Reason = stage
		})
		m.mu.Lock()
		defer m.mu.Unlock()
		result := verify(r, reason)
		if result.Code == "success" {
			result.evidence = currentBoot()
		}
		if !save(journal, result, func() bool { return true }) {
			result.Code = "unknown"
		}
		m.latest = result
	}()
	return r
}

const journalLimit = 1 << 20

var recordID = regexp.MustCompile("^[A-Z2-7]{26}$")
var packageStatus = regexp.MustCompile(`^(absent|(unknown|install|hold|deinstall|purge) (ok|reinstreq) (not-installed|config-files|half-installed|unpacked|half-configured|triggers-awaited|triggers-pending|installed))$`)

type bootEvidence struct {
	Machine string `json:"machine,omitempty"`
	Boot    string `json:"boot,omitempty"`
}

// 身份摘要只进入 Helper 私有记录，不能随 Result 传给 Web。
type diskRecord struct {
	Result
	bootEvidence
}

var machinePattern = regexp.MustCompile("^[0-9a-f]{32}$")
var bootPattern = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")

func currentBoot() bootEvidence {
	machine, err := os.ReadFile("/etc/machine-id")
	if err != nil {
		return bootEvidence{}
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return bootEvidence{}
	}
	return identifyBoot(strings.TrimSuffix(string(machine), "\n"), strings.TrimSuffix(string(boot), "\n"))
}

func identifyBoot(machine, boot string) bootEvidence {
	if !machinePattern.MatchString(machine) || machine == strings.Repeat("0", 32) || !bootPattern.MatchString(boot) {
		return bootEvidence{}
	}
	digest := func(value string) string {
		sum := sha256.Sum256([]byte("qishu-package-upgrade/" + value))
		return hex.EncodeToString(sum[:])
	}
	return bootEvidence{digest(machine), digest(boot)}
}

func rebootMarker() error {
	_, err := os.Lstat("/run/reboot-required")
	return err
}

func reviewReboot(r Result, now bootEvidence, check func(Result, string) Result, marker func() error) Result {
	r.RecordedReboot, r.Reboot = r.Reboot, "unknown"
	// 只用当前安装状态佐证重启判断，历史版本和执行结论保持原样。
	restarted := r.Code == "success" && r.Reason == "completed" && now.Machine != "" &&
		now.Machine == r.evidence.Machine && now.Boot != "" && r.evidence.Boot != "" && now.Boot != r.evidence.Boot
	r.evidence = bootEvidence{}
	if restarted && check(r, "completed").Code == "success" {
		r.Reboot = "no"
	}
	if err := marker(); err == nil {
		r.Reboot = "yes"
	} else if !errors.Is(err, os.ErrNotExist) {
		r.Reboot = "unknown"
	}
	return r
}

func validRecord(r Result) bool {
	if r.Feature != "" && (Request{"install", strings.Split(r.Feature, ",")}).Feature() != r.Feature {
		return false
	}
	if r.RecordedReboot != "" || r.evidence != (bootEvidence{}) && (r.Code != "success" ||
		!hashPattern.MatchString(r.evidence.Machine) || !hashPattern.MatchString(r.evidence.Boot)) {
		return false
	}
	if !recordID.MatchString(r.ID) || r.Started <= 0 || len(r.Rows) == 0 || r.Ticket != "" {
		return false
	}
	if r.Code == "running" {
		if r.Reboot != "" || r.Reason != "" {
			return false
		}
	} else if !slices.Contains([]string{"success", "failed", "partial", "unknown"}, r.Code) ||
		!slices.Contains([]string{"yes", "unknown"}, r.Reboot) ||
		!slices.Contains([]string{"completed", "locked", "source", "blocked", "drift", "install", "downloadFailed", "apt", "interrupted"}, r.Reason) {
		return false
	}
	seen := map[string]bool{}
	for _, p := range r.Rows {
		if seen[p.Name] || !namePattern.MatchString(p.Name) || !versionPattern.MatchString(p.Target) {
			return false
		}
		seen[p.Name] = true
		if r.Code == "success" && (r.Reason != "completed" || p.Status != "install ok installed" || p.Version != p.Target) {
			return false
		}
		if r.Code == "running" || p.Status == "" {
			if p.Version != "" || p.Status != "" || r.Code != "running" && r.Code != "unknown" {
				return false
			}
		} else if !packageStatus.MatchString(p.Status) || (p.Status == "absent" && p.Version != "") || (p.Status != "absent" && !versionPattern.MatchString(p.Version)) {
			return false
		}
	}
	return true
}

func readJournal(path string) (Result, error) {
	var r Result
	var disk diskRecord
	info, err := os.Lstat(path)
	if err != nil {
		return r, err
	}
	st := info.Sys().(*syscall.Stat_t)
	if info.Mode() != 0600 || st.Uid != 0 || st.Gid != 0 || st.Nlink != 1 || info.Size() > journalLimit {
		return r, os.ErrInvalid
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return r, os.ErrInvalid
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return r, os.ErrInvalid
	}
	// 替换带扩展 ACL 的文件会丢失外部权限配置。
	if _, err := unix.Fgetxattr(int(file.Fd()), "system.posix_acl_access", nil); !errors.Is(err, unix.ENODATA) && !errors.Is(err, unix.ENOTSUP) {
		return r, os.ErrInvalid
	}
	b, err := io.ReadAll(io.LimitReader(file, journalLimit+1))
	if err != nil || len(b) > journalLimit || json.Unmarshal(b, &disk, json.RejectUnknownMembers(true)) != nil {
		return Result{}, os.ErrInvalid
	}
	r = disk.Result
	r.evidence = disk.bootEvidence
	if !validRecord(r) {
		return Result{}, os.ErrInvalid
	}
	canonical, err := json.Marshal(disk)
	if err != nil || !bytes.Equal(b, canonical) {
		return Result{}, os.ErrInvalid
	}
	return r, nil
}

func save(path string, r Result, authorized func() bool) bool {
	b, err := json.Marshal(diskRecord{r, r.evidence})
	if err != nil || len(b) > journalLimit || !validRecord(r) {
		return false
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return false
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil || info.Sys().(*syscall.Stat_t).Uid != 0 || info.Mode()&0022 != 0 {
		return false
	}
	file, err := os.CreateTemp(dir.Name(), ".qishu-upgrade-")
	if err != nil {
		return false
	}
	defer os.Remove(file.Name())
	if err = file.Chown(0, 0); err == nil {
		_, err = file.Write(b)
	}
	if err == nil {
		err = file.Sync()
	}
	if file.Close() != nil || err != nil {
		return false
	}
	// 父目录仅 root 可写。替换前核实旧记录，终态只能覆盖本次意图。
	old, err := readJournal(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) || r.Code != "running" && (old.ID != r.ID || old.Code != "running") {
		return false
	}
	return authorized() && os.Rename(file.Name(), path) == nil && dir.Sync() == nil
}

func install(f Frame, progress func(string)) string {
	// 只使用 Helper 新建的目录，绝不接收索引路径和环境变量。
	dir, err := os.MkdirTemp("/var/lib", "qishu-apt-")
	if err != nil {
		return "apt"
	}
	defer os.RemoveAll(dir)
	if os.Chmod(dir, 0711) != nil {
		return "apt"
	}
	input, _ := json.Marshal([]any{f.Query, f.Digest, f.Target})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-B", "-c", script, "upgrade")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C.UTF-8", "HOME=/root", "DEBIAN_FRONTEND=noninteractive", "UCF_FORCE_CONFFOLD=1", "NEEDRESTART_MODE=l"}
	cmd.Stdin = bytes.NewReader(input)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	reader, writer, err := os.Pipe()
	if err != nil {
		return "apt"
	}
	defer reader.Close()
	cmd.ExtraFiles = []*os.File{writer}
	if err = cmd.Start(); err != nil {
		writer.Close()
		return "apt"
	}
	writer.Close()
	// 仅接收固定阶段标志，不读取维护脚本的标准输出。
	var stage [1]byte
	for _, name := range []string{"download", "configure"} {
		if _, err = reader.Read(stage[:]); err != nil {
			break
		}
		progress(name)
	}
	if cmd.Wait() == nil {
		return "completed"
	}
	if ctx.Err() != nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() < 0 {
		return "interrupted"
	}
	switch cmd.ProcessState.ExitCode() {
	case 10:
		return "locked"
	case 11:
		return "source"
	case 12, 16, 17, 18:
		return "blocked"
	case 13:
		return "drift"
	case 14:
		return "install"
	case 15:
		return "downloadFailed"
	}
	return "apt"
}

func verify(r Result, reason string) Result {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/dpkg-query", "-W", "-f=${Package}:${Architecture} ${Version} ${Status}\\n")
	cmd.Env = []string{"LC_ALL=C"}
	return verifyCommand(r, reason, cmd)
}

func verifyCommand(r Result, reason string, cmd *exec.Cmd) Result {
	r.Code, r.Reason, r.Reboot = "unknown", reason, "unknown"
	r.Rows = append([]Actual(nil), r.Rows...)
	for i := range r.Rows {
		r.Rows[i].Version = ""
		r.Rows[i].Status = ""
	}
	out, err := boundedOutput(cmd)
	if err != nil {
		return r
	}
	markerErr := rebootMarker()
	return classify(r, string(out), markerErr)
}

func classify(r Result, output string, markerErr error) Result {
	records := map[string][]string{}
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		parts := strings.Fields(line)
		if len(parts) != 5 || records[parts[0]] != nil {
			return r
		}
		records[parts[0]] = parts
	}
	if markerErr == nil {
		r.Reboot = "yes"
	} else {
		// 标记缺失无法排除内核或 DKMS 等更新需要重启。
		r.Reboot = "unknown"
	}
	applied, configured := 0, 0
	for i, p := range r.Rows {
		rec := records[p.Name]
		if rec == nil {
			rec = records[strings.Split(p.Name, ":")[0]+":all"]
		}
		if rec == nil {
			r.Rows[i].Status = "absent"
			continue
		}
		r.Rows[i].Version = rec[1]
		r.Rows[i].Status = strings.Join(rec[2:], " ")
		if rec[1] == p.Target {
			applied++
			if r.Rows[i].Status == "install ok installed" {
				configured++
			}
		}
	}
	switch {
	case r.Reason == "completed" && configured == len(r.Rows):
		r.Code = "success"
	case r.Reason == "blocked" || r.Reason == "locked" || r.Reason == "source" || r.Reason == "drift":
		r.Code = "failed"
	case r.Reason == "interrupted" && (applied == 0 || configured == len(r.Rows)):
		r.Code = "unknown"
	case applied > 0:
		r.Code = "partial"
	default:
		r.Code = "failed"
	}
	return r
}
