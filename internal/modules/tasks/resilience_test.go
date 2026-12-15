package tasks

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestChainRejectsUnsafeTargets(t *testing.T) {
	a := Draft{Name: "qishu-a.timer", User: "tester", Success: "qishu-b.timer"}
	b := Draft{Name: a.Success, User: a.User, Success: "qishu-c.timer"}
	c := Draft{Name: b.Success, User: a.User}
	lookup := func(name string) (Draft, bool) {
		if name == b.Name {
			return b, true
		}
		return c, name == c.Name
	}
	if !validChain(a, lookup, nil) {
		t.Fatal("valid chain")
	}
	for _, target := range []string{a.Name, b.Name, "qishu-absent.timer"} {
		c.Success = target
		if validChain(a, lookup, nil) {
			t.Fatal(target)
		}
	}
	c.Success = ""
	for _, c.User = range []string{"root", "other"} {
		if validChain(a, lookup, nil) {
			t.Fatal(c.User)
		}
	}
	for _, d := range []Draft{{Success: "qishu-b.timer\nExecStartPost=+/bin/sh"}, {Name: a.Name, Success: a.Name}, {Timeout: -1}, {Timeout: 86401}, {Interval: 86401}, {Retries: 1}, {Retries: 11, Interval: 1}, {Retries: -1}} {
		if d.validPolicy() {
			t.Fatal(d)
		}
	}
}

func TestIndependentRetry(t *testing.T) {
	d := Draft{Name: "qishu-try.timer", User: "tester"}
	if d.commands("%d/script") != "ExecStart=/bin/sh %d/script\n" {
		t.Fatal("legacy command")
	}
	d.Success = "qishu-next.timer"
	d.Retries = 1
	d.Interval = 1
	d.Timeout = 10
	commands := d.commands("%d/script")
	if !strings.HasSuffix(commands, "ExecStartPost=+/usr/bin/systemctl --no-block --job-mode=fail start qishu-next.service\n") || strings.Contains(commands, "OnSuccess=") {
		t.Fatal(commands)
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "task.sh")
	if err := os.WriteFile(script, []byte("if test -f tried; then exit 0; fi\ntouch tried; exit 7\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", d.attemptLoop(), "sh", script)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "attempt 1\nexit 7\nattempt 2\nexit 0\n" {
		t.Fatalf("%s %v", out, err)
	}
}

func TestAttemptRedaction(t *testing.T) {
	for raw, want := range map[string]string{
		"password=synthetic\n<b>": "[REDACTED]",
		"attempt 11":              "attempt 11", "exit 124": "exit 124", "attempt 12": "[REDACTED]", "exit 1 secret": "[REDACTED]",
		"timeout: sending signal TERM to command ‘/bin/sh’": "timeout",
		"timeout: sending signal TERM to command '/bin/sh'": "timeout",
		"timeout: sending signal TERM to command 'secret'":  "[REDACTED]",
	} {
		if redact(raw) != want {
			t.Fatal(raw)
		}
	}
}

func TestPolicyBoundToPlan(t *testing.T) {
	d := Draft{Name: "qishu-copy.timer", User: "tester", Script: "true", Calendar: "daily"}
	previous := d.render("1000:1000")
	if strings.Contains(previous[units+d.Name], "timeout") || strings.Contains(previous[units+d.Name], "success") {
		t.Fatal("legacy metadata changed")
	}
	base := revision(d, "1000:1000", "")
	d.Timeout = 30
	d.Retries = 2
	d.Interval = 5
	d.Success = "qishu-next.timer"
	if revision(d, "1000:1000", "") == base || versionID(d) != versionID(Draft{User: d.User, Script: d.Script}) {
		t.Fatal("policy must affect the plan but not the script version")
	}
	script := "/run/credentials/" + d.service() + "/script"
	s := map[string]string{"ExecStart": "path=/bin/sh ; argv[]=/bin/sh -c " + d.attemptLoop() + " sh " + script + " ;", "ExecStartPost": "argv[]=" + postStart + "qishu-next.service ;"}
	if !d.loaded(s, script) {
		t.Fatal("loaded plan rejected")
	}
	d.Timeout++
	if d.loaded(s, script) {
		t.Fatal("stale timeout")
	}
	d.Timeout--
	d.Success = "qishu-other.timer"
	if d.loaded(s, script) {
		t.Fatal("stale target")
	}
}

func TestSplitJournalScope(t *testing.T) {
	service := "qishu-copy.service"
	id := strings.Repeat("c", 32)
	logs := strings.Join(evidenceArgs(service, id), " ")
	if strings.Contains(logs, "--system") || !strings.HasSuffix(logs, " _SYSTEMD_UNIT="+service+" _SYSTEMD_INVOCATION_ID="+id) {
		t.Fatal(logs)
	}
	summary := strings.Join(evidenceArgs(service, ""), " ")
	if !strings.Contains(summary, "--system") || !strings.Contains(summary, "_PID=1 UNIT="+service) {
		t.Fatal(summary)
	}
}

func TestSuccessOnlyRequiresSeparateMainProcess(t *testing.T) {
	d := Draft{Name: "qishu-a.timer", Success: "qishu-b.timer"}
	const script = "/run/credentials/qishu-a.service/script"
	if !strings.HasPrefix(d.commands(script), "ExecStart=:/bin/sh -c '") || !strings.Contains(d.attemptLoop(), `/bin/sh "$1"; rc=$?`) {
		t.Fatal("script could handle the main process signal")
	}
	s := map[string]string{"ExecStart": "path=/bin/sh ; argv[]=/bin/sh " + script + " ;", "ExecStartPost": "argv[]=" + postStart + "qishu-b.service ;"}
	if d.loaded(s, script) {
		t.Fatal("unwrapped success chain accepted")
	}
}

func TestIncompleteUpstream(t *testing.T) {
	dir := t.TempDir()
	d := Draft{Name: "qishu-b.timer"}
	if err := os.Symlink("/dev/null", filepath.Join(dir, "qishu-mask.service")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "qishu-parent.service"), []byte(Draft{Success: d.Name}.commands("%d/script")), 0600); err != nil {
		t.Fatal(err)
	}
	parents, complete := upstream(d, dir, func(path string) (string, bool) {
		if filepath.Base(path) == "qishu-mask.service" {
			return readFile(path)
		}
		b, err := os.ReadFile(path)
		return string(b), err == nil
	})
	if complete || len(parents) != 1 || parents[0] != "qishu-parent.timer" {
		t.Fatal(parents, complete)
	}
	c := &Control{UpstreamIncomplete: !complete}
	if c.canDelete() {
		t.Fatal("unknown incoming links")
	}
	rev := baseline(d, c)
	c.UpstreamIncomplete = false
	if !c.canDelete() || baseline(d, c) == rev {
		t.Fatal("confirmation not bound to completeness")
	}
}
