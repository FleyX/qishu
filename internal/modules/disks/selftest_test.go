package disks

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestSelfTestGrant(t *testing.T) {
	for _, change := range []string{"long", "read", "replacement", "replay"} {
		q := Check{Name: "sda", Fingerprint: fingerprint("one"), Test: "short"}
		owner := fingerprint("owner")
		seq := "1"
		calls := 0
		g := Grants{}
		run := func() Result {
			return g.run(t.Context(), q, owner, func(context.Context, Check) (target, string) {
				return target{name: q.Name, id: q.Fingerprint, seq: seq, test: q.Test}, ""
			}, func(context.Context, target) Result { calls++; return Result{Code: "started"} })
		}
		q.Ticket = run().Ticket
		q.Confirmed = true
		switch change {
		case "long":
			q.Test = "long"
		case "read":
			q.Test = ""
		case "replacement":
			seq = "2"
		case "replay":
			if run().Code != "started" || calls != 1 {
				t.Fatal(change)
			}
			calls = 0
		}
		if run().Code != "changed" || calls != 0 {
			t.Fatal(change)
		}
	}
}

func TestSelfTestWorkflow(t *testing.T) {
	ata := func(status int, support bool) string {
		return fmt.Sprintf(`{"smart_status":{"passed":true},"temperature":{"current":0},"ata_smart_data":{"capabilities":{"self_tests_supported":%t},"self_test":{"status":{"value":%d}}},"ata_smart_self_test_log":{"standard":{"table":[{"type":{"value":2},"status":{"value":%d}}]}}}`, support, status, status)
	}
	nvme := func(op, result int) string {
		return fmt.Sprintf(`{"nvme_self_test_log":{"current_self_test_operation":{"value":%d},"current_self_test_completion_percent":0,"table":[{"self_test_code":{"value":1},"self_test_result":{"value":%d}}]}}`, op, result)
	}
	for _, tc := range []struct {
		kind, test, before, after, code, state, typ string
		progress                                    int
	}{
		{"sat", "long", ata(0, true), ata(249, true), "started", "running", "unknown", 10},
		{"nvme", "short", nvme(0, 0), nvme(1, 0), "started", "running", "short", 0},
		{"sat", "short", ata(248, true), "", "busy", "running", "unknown", 20},
		{"nvme", "long", nvme(2, 0), "", "busy", "running", "long", 0},
		{"sat", "short", ata(0, false), "", "unsupported", "unsupported", "unknown", -1},
		{"sat", "long", ata(0, true), ata(0, true), "unknown", "unknown", "unknown", -1},
		{"sat", "", ata(112, true), "", "ok", "failed", "long", -1},
		{"sat", "", ata(16, true), "", "ok", "unknown", "long", -1},
		{"nvme", "", nvme(0, 7), "", "ok", "failed", "short", -1},
		{"nvme", "", nvme(0, 0), "", "ok", "passed", "short", -1},
		{"nvme", "", nvme(0, 2), "", "ok", "unknown", "short", -1},
		{"sat", "short", `{"temperature":{"current":0}}`, "", "unknown", "unknown", "unknown", -1},
	} {
		calls := 0
		r := selfCheck(target{kind: tc.kind, test: tc.test}, func(args ...string) ([]byte, int) {
			calls++
			if calls == 2 {
				if strings.Join(args, " ") != "-j -t "+tc.test {
					t.Fatal(args)
				}
				return []byte("{}"), 0
			}
			if calls == 3 {
				return []byte(tc.after), 0
			}
			return []byte(tc.before), 0
		}, func() bool { return true })
		if r.Code != tc.code || r.Reading == nil || (tc.after == "") != (calls == 1) || calls > 3 {
			t.Fatal(tc, r, calls)
		}
		report := r.Reading.Test
		if report.State != tc.state || report.Kind != tc.typ || tc.progress >= 0 && (report.Progress == nil || *report.Progress != tc.progress) {
			t.Fatal(tc, report)
		}
	}
}

func TestSelfTestReadEvidence(t *testing.T) {
	const old = `"nvme_self_test_log":{"current_self_test_operation":{"value":0},"table":[{"self_test_code":{"value":1},"self_test_result":{"value":0}}]}`
	for _, tc := range []struct {
		name, kind, fields  string
		exit                int
		code, health, state string
	}{
		{"partial", "nvme", old + `,"smart_status":{"passed":true}`, 4, "failed", "unknown", "unknown"},
		{"partialAlarm", "nvme", old + `,"smart_status":{"passed":false}`, 4, "failed", "bad", "unknown"},
		{"partialRunning", "nvme", `"nvme_self_test_log":{"current_self_test_operation":{"value":2}}`, 4, "failed", "unknown", "running"},
		{"missingOperation", "nvme", `"smart_status":{"passed":true}`, 0, "unknown", "good", "unknown"},
		{"unsupported", "sat", `"ata_smart_data":{"capabilities":{"self_tests_supported":false}}`, 0, "unsupported", "unknown", "unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, action := range []string{"", "short"} {
				r := selfCheck(target{kind: tc.kind, test: action}, func(args ...string) ([]byte, int) {
					if args[1] == "-t" {
						t.Fatal("unexpected start")
					}
					return []byte(`{"temperature":{"current":0},` + tc.fields + `}`), tc.exit
				}, func() bool { t.Fatal("unexpected authorization"); return false })
				want := tc.code
				if action == "" && tc.exit == 0 {
					want = "ok"
				}
				if r.Code != want || r.Reading == nil || r.Reading.State != tc.health || r.Reading.Celsius == nil || *r.Reading.Celsius != 0 || r.Reading.Test.State != tc.state {
					t.Fatalf("%s: %s %+v", action, r.Code, r.Reading)
				}
			}
		})
	}
}

func TestSelfTestRecheckAndStartFailure(t *testing.T) {
	const old = `{"nvme_self_test_log":{"current_self_test_operation":{"value":0},"table":[{"self_test_code":{"value":1},"self_test_result":{"value":0}}]}}`
	for _, valid := range []bool{false, true} {
		calls, starts := 0, 0
		r := selfCheck(target{kind: "nvme", test: "short"}, func(args ...string) ([]byte, int) {
			calls++
			if args[1] == "-t" {
				starts++
				return nil, 4
			}
			return []byte(old), 0
		}, func() bool { return valid })
		if !valid {
			if calls != 1 || starts != 0 || r.Code != "changed" {
				t.Fatal(calls, starts, r)
			}
		} else if calls != 3 || starts != 1 || r.Code != "unknown" || r.Reading == nil || r.Reading.Test.State != "unknown" {
			t.Fatal(calls, starts, r)
		}
	}
}

func TestInvalidHealthCannotAuthorize(t *testing.T) {
	r := selfCheck(target{kind: "nvme", test: "short"}, func(...string) ([]byte, int) {
		return []byte(`{"smart_status":{"passed":"yes"},"nvme_self_test_log":{"current_self_test_operation":{"value":0}}}`), 0
	}, func() bool { t.Fatal("unexpected authorization"); return false })
	if r.Code != "failed" || r.Reading != nil {
		t.Fatal(r)
	}
}
