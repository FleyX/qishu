package disks

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestSingleUse(t *testing.T) {
	owner := fingerprint("session")
	q := Check{Test: "short", Name: "sda", Fingerprint: fingerprint("one")}
	initial := target{test: q.Test, name: q.Name, id: q.Fingerprint, seq: "10"}
	for _, tc := range []string{"ok", "expired", "owner", "replaced", "renamed", "after", "missing", "unsupported", "tool", "cancel"} {
		t.Run(tc, func(t *testing.T) {
			g := Grants{}
			current := initial
			calls := 0
			code := ""
			run := func(who string) Result {
				return g.run(t.Context(), q, who, func(context.Context, Check) (target, string) { return current, code }, func(context.Context, target) Result {
					calls++
					if tc == "after" {
						current.seq = "11"
					}
					return Result{Code: "ok"}
				})
			}
			q.Confirmed = false
			q.Ticket = ""
			q.Name = "sda"
			preview := run(owner)
			if preview.Code != "ready" || calls != 0 {
				t.Fatal(preview, calls)
			}
			if tc == "cancel" {
				return
			}
			q.Confirmed = true
			q.Ticket = preview.Ticket
			who := owner
			want, n := "changed", 0
			switch tc {
			case "ok":
				want, n = "ok", 1
			case "expired":
				g[q.Ticket] = grant{initial, owner, time.Now().Add(-time.Minute)}
			case "replaced":
				current.seq = "11"
			case "renamed":
				q.Name = "sdb"
			case "tool":
				current.tool.Ino++
			case "owner":
				who = fingerprint("other")
			case "after":
				want, n = "unknown", 1
			default:
				code = tc
				want = tc
			}
			if got := run(who); got.Code != want || run(owner).Code != "changed" || calls != n {
				t.Fatal(got, calls)
			}
		})
	}
}
func TestSMART(t *testing.T) {
	for _, tc := range []struct {
		body        string
		exit        int
		code, state string
	}{
		{`{"smart_status":{"passed":true},"temperature":{"current":0}}`, 0, "ok", "good"},
		{`{"smart_status":{"passed":false}}`, 8, "ok", "bad"},
		{`{"smart_support":{"available":false}}`, 4, "unsupported", "unsupported"},
		{`{"smart_status":{"passed":true}}`, 2, "failed", ""},
		{`{}`, 0, "failed", ""}, {"invalid", 0, "failed", ""},
	} {
		r := selfCheck(target{kind: "sat"}, func(...string) ([]byte, int) { return []byte(tc.body), tc.exit }, nil)
		if r.Code != tc.code || tc.state != "" && (r.Reading == nil || r.Reading.State != tc.state) || tc.state == "good" && *r.Reading.Celsius != 0 {
			t.Fatal(r)
		}
	}
}

// 仅启动测试二进制生成合成输出，禁止调用系统工具或设备。
func TestSMARTOutput(t *testing.T) {
	if os.Getenv("QISHU_TEST_SMART_OUTPUT") == "overflow" {
		os.Stdout.WriteString(`{"smart_status":{"passed":true}}` + strings.Repeat(" ", smartLimit))
		os.Exit(0)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSMARTOutput$")
	cmd.Env = []string{"QISHU_TEST_SMART_OUTPUT=overflow"}
	if r, status := runSMART(ctx, cmd); status != -1 || r != nil || ctx.Err() != nil || cmd.ProcessState == nil {
		t.Fatal(r, ctx.Err())
	}
}

func TestProbeTimeoutConsumesGrant(t *testing.T) {
	g := Grants{}
	owner := fingerprint("session")
	q := Check{Test: "short", Name: "sda", Fingerprint: fingerprint("one")}
	lookup := func(context.Context, Check) (target, string) {
		return target{test: q.Test, name: q.Name, id: q.Fingerprint}, ""
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	probe := func(context.Context, target) Result {
		calls++
		cancel()
		return Result{Code: "ok", Reading: &Reading{State: "good"}}
	}
	r := g.run(ctx, q, owner, lookup, probe)
	q.Ticket = r.Ticket
	q.Confirmed = true
	if r = g.run(ctx, q, owner, lookup, probe); r.Code != "unknown" || r.Reading != nil {
		t.Fatal(r)
	}
	if r = g.run(t.Context(), q, owner, lookup, probe); r.Code != "changed" || calls != 1 {
		t.Fatal(r, calls)
	}
}

func TestDirectHealthRead(t *testing.T) {
	owner := fingerprint("session")
	q := Check{Name: "sda", Fingerprint: fingerprint("disk")}
	current := target{name: q.Name, id: q.Fingerprint, seq: "1"}
	lookup := func(context.Context, Check) (target, string) { return current, "" }
	calls := 0
	g := Grants{}
	probe := func(_ context.Context, disk target) Result {
		calls++
		if disk.test != "" {
			t.Fatal("unexpected self-test")
		}
		if calls == 2 {
			current.seq = "2"
		}
		return Result{Code: "ok", Reading: &Reading{State: "good"}}
	}
	if r := g.run(t.Context(), q, owner, lookup, probe); r.Code != "ok" || r.Sequence != "1" || len(g) != 0 || calls != 1 {
		t.Fatal(r, calls)
	}
	if r := g.run(t.Context(), q, owner, lookup, probe); r.Code != "unknown" || r.Reading != nil || calls != 2 {
		t.Fatal(r, calls)
	}
}

func TestPowerBeforeHealth(t *testing.T) {
	for _, tt := range []struct {
		kind, output string
		status       int
		mode         string
	}{
		{"sat", "Device is in STANDBY mode, exit(3)", 3, "standby"},
		{"sat", "Device is in ACTIVE or IDLE mode", 0, "activeOrIdle"},
		{"sat", "Device is in IDLE_A mode, exit(3)", 3, "idle"},
		{"sat", "Device is in SLEEP mode, exit(3)", 3, "sleep"},
		{"sat", "CHECK POWER MODE not implemented, exit(5)", 5, "unsupported"},
		{"sat", "CHECK POWER MODE returned unknown value 0x03, exit(5)", 5, "unknown"},
		{"sat", "Device is in STANDBY mode, exit(3)", 2, "failed"},
		{"nvme", "", 0, "unsupported"},
	} {
		t.Run(tt.mode, func(t *testing.T) {
			awake := false
			sampled := false
			result := sampleSMART(target{kind: tt.kind}, func(args ...string) ([]byte, int) {
				switch strings.Join(args, " ") {
				case "-n idle,3,5":
					if awake || sampled || tt.kind != "sat" {
						t.Fatal(args)
					}
					sampled = true
					return []byte(tt.output + "\n"), tt.status
				case "-j -H -A -c -l selftest":
					if awake || tt.kind == "sat" && !sampled {
						t.Fatal(args)
					}
					awake = true
					return []byte(`{"temperature":{"current":32},"smart_status":{"passed":true}}`), 0
				default:
					t.Fatal(args)
					return nil, -1
				}
			}, func() bool { return true })
			if !awake || result.Power.Mode != tt.mode || result.Power.At <= 0 || result.Power.At > result.Reading.At || result.Reading.State != "good" || *result.Reading.Celsius != 32 {
				t.Fatal(result)
			}
		})
	}
}
func TestKeepPowerOnFailedHealth(t *testing.T) {
	for _, current := range []bool{true, false} {
		r := sampleSMART(target{kind: "sat"}, func(args ...string) ([]byte, int) {
			if args[0] == "-n" {
				return []byte("Device is in STANDBY mode, exit(3)"), 3
			}
			if !current {
				t.Fatal("read after replacement")
			}
			return nil, 2
		}, func() bool { return current })
		if current && (r.Code != "failed" || r.Power.Mode != "standby" || r.Reading != nil) || !current && (r.Code != "changed" || r.Power != nil) {
			t.Fatal(r)
		}
	}
}

func TestManualAndPlannedSelfTestLock(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "disk")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if !lockSelfTest(int(file.Fd())) {
		t.Fatal("lock")
	}
	check := func(want string) {
		cmd := exec.CommandContext(t.Context(), "python3", "-I", "-c", `
import runpy,sys
with open(sys.argv[1],'rb') as disk:
    print(runpy.run_path('../tasks/smart.py')['lock_device'](disk.fileno()))
`, file.Name())
		if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != want {
			t.Fatalf("%s %v", out, err)
		}
	}
	check("False")
	file.Close()
	check("True")
}
