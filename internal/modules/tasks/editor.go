package tasks

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Draft struct {
	Timeout    int    `json:"timeout,omitempty"`
	Retries    int    `json:"retries,omitempty"`
	Interval   int    `json:"interval,omitempty"`
	Success    string `json:"success,omitempty"`
	Source     string `json:"source,omitempty"`
	History    string `json:"history,omitempty"`
	Retain     int    `json:"retain,omitempty"`
	Name       string `json:"name"`
	User       string `json:"user"`
	Calendar   string `json:"calendar"`
	Boot       int    `json:"boot"`
	Persistent bool   `json:"persistent"`
	Script     string `json:"script"`
	Reference  string `json:"reference"`
	Revision   string `json:"revision"`
}
type Request struct {
	Smart            *SmartPlan        `json:"smart,omitempty"`
	Credential       *Credential       `json:"credential,omitempty"`
	Replication      *Replication      `json:"replication,omitempty"`
	Schedule         *SnapshotSchedule `json:"schedule,omitempty"`
	Owner            string            `json:"owner,omitempty"`
	Pool             string            `json:"pool,omitempty"`
	Version          string            `json:"version,omitempty"`
	AuthorizedTarget string            `json:"authorizedTarget,omitempty"`
	Action           string            `json:"action"`
	Draft            Draft             `json:"draft"`
	Confirmed        bool              `json:"confirmed"`
}
type Result struct {
	Smart           *SmartPlan        `json:"smart,omitempty"`
	ReplicaTasks    []ReplicaTask     `json:"replicaTasks,omitempty"`
	ReplicaPartial  bool              `json:"replicaPartial,omitempty"`
	Drill           *DrillEvidence    `json:"drill,omitempty"`
	CredentialState string            `json:"credentialState,omitempty"`
	Authorization   string            `json:"authorization,omitempty"`
	ReplicaFailure  int64             `json:"replicaFailure,omitempty"`
	ReplicaBlocked  bool              `json:"replicaBlocked,omitempty"`
	DeletedCloud    bool              `json:"-"`
	ScheduleID      string            `json:"scheduleId,omitempty"`
	Schedule        *SnapshotSchedule `json:"schedule,omitempty"`
	Replication     []ReplicationItem `json:"replication,omitempty"`
	Scrub           *ScrubPlan        `json:"scrub,omitempty"`
	Report          *ImportReport     `json:"report,omitempty"`
	ReadOnly        string            `json:"readOnly,omitempty"`
	CleanupPending  bool              `json:"cleanupPending,omitempty"`
	Code            string            `json:"code"`
	Users           []string          `json:"users"`
	Zone            string            `json:"zone"`
	Times           []string          `json:"times"`
	Draft           Draft             `json:"draft"`
	Control         *Control          `json:"control,omitempty"`
}

var (
	ValidName       = regexp.MustCompile(`^qishu-[a-z][a-z0-9_]{0,39}\.timer$`)
	calendarPattern = regexp.MustCompile(`^[a-zA-Z0-9*~:., /_+-]{1,180}$`)
	pathPattern     = regexp.MustCompile(`^/opt/([a-zA-Z0-9_-]+/)*[a-zA-Z0-9_-]+\.sh$`)
	username        = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
)

func accounts() map[string]string {
	web, err := user.Lookup("qishu")
	if err != nil {
		return nil
	}
	b, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return nil
	}
	users := localAccounts(string(b), web, user.LookupId)
	users["root"] = "0:0"
	return users
}

func localAccounts(passwd string, web *user.User, lookup func(string) (*user.User, error)) map[string]string {
	out := map[string]string{}
	counts := map[int]int{}
	names := map[string]int{}
	for _, line := range strings.Split(passwd, "\n") {
		if f := strings.Split(line, ":"); len(f) == 7 {
			uid, _ := strconv.Atoi(f[2])
			counts[uid]++
			names[f[0]]++
		}
	}
	for _, line := range strings.Split(passwd, "\n") {
		f := strings.Split(line, ":")
		if len(f) != 7 || !username.MatchString(f[0]) || f[0] == "qishu" || f[0] == "root" || filepath.Base(f[6]) == "false" || filepath.Base(f[6]) == "nologin" {
			continue
		}
		uid, _ := strconv.Atoi(f[2])
		gid, _ := strconv.Atoi(f[3])
		if names[f[0]] != 1 || counts[uid] != 1 || f[2] == web.Uid || f[3] == web.Gid || strconv.Itoa(uid) != f[2] || strconv.Itoa(gid) != f[3] || uid < 1000 || uid > 60000 || gid < 1000 || gid > 60000 {
			continue
		}
		a, e := lookup(f[2])
		if e == nil && a.Uid == f[2] && a.Username == f[0] && a.Gid == f[3] {
			out[f[0]] = f[2] + ":" + f[3]
		}
	}
	return out
}
func run(ctx context.Context, bin string, args ...string) (string, bool) {
	cmd := exec.CommandContext(ctx, "/usr/bin/"+bin, args...)
	cmd.Env = []string{"LC_ALL=C", "SYSTEMD_COLORS=0", "PATH=/usr/sbin:/usr/bin"}
	pipe, e := cmd.StdoutPipe()
	if e != nil || cmd.Start() != nil {
		return "", false
	}
	const limit = 64 << 10
	b, e := io.ReadAll(io.LimitReader(pipe, limit+1))
	pipe.Close()
	status := cmd.Wait()
	if e != nil || len(b) > limit {
		return "", false
	}
	return strings.TrimSpace(string(b)), status == nil
}
func preview(ctx context.Context, d Draft) Result {
	z, _ := time.Now().Zone()
	if p, e := os.Readlink("/etc/localtime"); e == nil {
		z = strings.TrimPrefix(p, "/usr/share/zoneinfo/") + " (" + z + ")"
	}
	r := Result{Zone: z, Code: "calendar"}
	if d.Boot != 0 {
		if d.Calendar == "" && d.Boot > 0 && d.Boot <= 86400 && !d.Persistent {
			r.Code = "ok"
		}
		return r
	}
	if !calendarPattern.MatchString(d.Calendar) || strings.TrimSpace(d.Calendar) != d.Calendar {
		return r
	}
	out, ok := run(ctx, "systemd-analyze", "calendar", "--iterations=5", "--", d.Calendar)
	if !ok {
		return r
	}
	for _, l := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(l), ": ")
		if (k == "Next elapse" || strings.HasPrefix(k, "Iteration #")) && v != "never" && v != "" {
			r.Times = append(r.Times, v)
		}
	}
	if len(r.Times) > 0 {
		r.Code = "ok"
	} else {
		r.Code = "expired"
	}
	return r
}
func hash(v string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(v))) }
func revision(d Draft, identity, external string) string {
	d.Revision = ""
	b, _ := json.Marshal(d)
	return hash(string(b) + identity + external)
}
