package disks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSavedSelfTest(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	uid := uint32(os.Getuid())
	q := Check{Name: "sda", Fingerprint: strings.Repeat("a", 64), Test: "short"}
	row := newManual(q)
	row.State = "started"
	row.Attempt = row.At
	row.End = row.At + 1
	row.Prior = []entry{{1, 0, 12}}
	save := func(r evidence) {
		t.Helper()
		if err := r.append(root, uid); err != nil {
			t.Fatal(err)
		}
	}
	save(row)
	check := func(log []entry, report SelfTest, want string) {
		t.Helper()
		rows, partial := readHistory(root, uid)
		if partial || len(rows) != 1 {
			t.Fatal(rows, partial)
		}
		if reconcileTest(rows, strings.Repeat("b", 64), log, &report, row.End) != nil {
			t.Fatal("replacement")
		}
		update := reconcileTest(rows, row.Target, log, &report, row.End)
		if want == "" {
			if update != nil {
				t.Fatal(update)
			}
			return
		}
		if update == nil || update.State != want {
			t.Fatal(want, update)
		}
		save(*update)
	}
	check(row.Prior, SelfTest{State: "running", Kind: "unknown"}, "inProgress")
	good := SelfTest{State: "passed", Kind: "short"}
	check(row.Prior, good, "unknown")
	check([]entry{{1, 0, 13}, {1, 0, 12}}, SelfTest{State: "passed", Kind: "long"}, "")
	check([]entry{{1, 0, 13}, {1, 0, 11}}, good, "")
	check([]entry{{1, 0, 13}, {1, 0, 12}}, good, "passed")
	check(nil, SelfTest{}, "")
	other := row
	other.Timer = "qishu-smart_weekly.timer"
	other.Run = strings.Repeat("b", 32)
	other.At += 100
	other.End += 100
	other.Attempt += 100
	save(other)
	rows, partial := readHistory(root, uid)
	if partial || len(rows) != 2 || rows[1].State != "passed" {
		t.Fatal(rows)
	}
	update := reconcileTest(rows, row.Target, []entry{{1, 112, 15}, {1, 0, 12}}, &SelfTest{Kind: "short", State: "failed"}, other.End)
	if update == nil || update.Timer != other.Timer || update.State != "failed" {
		t.Fatal(update)
	}
	save(*update)
	if err := os.Symlink(filepath.Join(root, "manual.jsonl"), filepath.Join(root, "qishu-smart_alt.timer.jsonl")); err != nil {
		t.Fatal(err)
	}
	rows, partial = readHistory(root, uid)
	if !partial || len(rows) != 2 || rows[0].State != "failed" {
		t.Fatal(rows, partial)
	}
}
func TestMissingBaseline(t *testing.T) {
	r := newManual(Check{Name: "sda", Fingerprint: strings.Repeat("a", 64), Test: "short"})
	r.End = r.At
	r.Attempt = r.At
	r.State = "started"
	root := filepath.Join(t.TempDir(), "history")
	uid := uint32(os.Getuid())
	if err := r.append(root, uid); err != nil {
		t.Fatal(err)
	}
	rows, partial := readHistory(root, uid)
	if partial || len(rows) != 1 || rows[0].Prior != nil {
		t.Fatal(rows)
	}
	if u := reconcileTest(rows, r.Target, []entry{{1, 0, 5}}, &SelfTest{Kind: "short", State: "passed"}, r.End); u == nil || u.State != "unknown" {
		t.Fatal(u)
	}
}

func TestManualSelfTestRecord(t *testing.T) {
	for _, state := range []string{"started", "busy", "startFailed", "unknown"} {
		t.Run(state, func(t *testing.T) {
			q := Check{Name: "sda", Fingerprint: strings.Repeat("a", 64), Test: "long"}
			g := Grants{}
			var saved []evidence
			run := func() Result {
				return g.runRecorded(t.Context(), q, fingerprint("user"), func(context.Context, Check) (target, string) {
					return target{name: q.Name, id: q.Fingerprint, test: q.Test, seq: "1"}, ""
				}, func(_ context.Context, _ target, r *evidence) Result {
					if state != "busy" {
						r.Attempt = r.At
					}
					if state == "startFailed" {
						return Result{Code: "unknown", startFailed: true}
					}
					return Result{Code: state}
				}, func(r evidence) error { saved = append(saved, r); return nil })
			}
			q.Ticket = run().Ticket
			if len(saved) != 0 || q.Ticket == "" {
				t.Fatal(saved)
			}
			q.Confirmed = true
			result := run()
			if state == "startFailed" && result.Code != "startFailed" {
				t.Fatal(result)
			}
			if run().Code != "changed" || len(saved) != 1 || !saved[0].valid("manual") || saved[0].State != state {
				t.Fatal(saved)
			}
		})
	}
}
func TestReportShape(t *testing.T) {
	empty := entries([]byte(`{"ata_smart_self_test_log":{"standard":{"count":0}}}`), "sat")
	ata := entries([]byte(`{"ata_smart_self_test_log":{"standard":{"table":[{"type":{"value":1},"status":{"value":0},"lifetime_hours":18}]}}}`), "sat")
	nvme := entries([]byte(`{"nvme_self_test_log":{"table":[{"self_test_code":{"value":2},"self_test_result":{"value":7},"power_on_hours":20}]}}`), "nvme")
	if !addedReport(empty, ata) || addedReport(nil, ata) || addedReport(ata, ata) || len(nvme) != 1 || nvme[0] != (entry{2, 7, 20}) {
		t.Fatal(empty, ata, nvme)
	}
}
