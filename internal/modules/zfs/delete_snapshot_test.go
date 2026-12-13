package zfs

import (
	"errors"
	"strings"
	"testing"
)

const childRows = "\ntank/data/sub volume 6 2 - none - - - - - - - off - off - - - - -\ntank/data/sub@old snapshot 7 3 - - 0 off - - - - - - - - - - - - -"

func TestSnapshotDelete(t *testing.T) {
	for _, mode := range []string{"single", "batch", "recursive", "replace", "drift", "partial", "outside", "lost"} {
		t.Run(mode, func(t *testing.T) {
			var g SnapshotGrants
			f := restoreFixture("delete")
			f.Recursive = mode != "single" && mode != "batch"
			if mode == "batch" {
				f.Additional = []string{"tank/data@new"}
			}
			other := strings.ReplaceAll(strings.Replace(childRows, "7 3", "8 5", 1), "/sub", "/other")
			raw := baseRows + newerRow + childRows + other
			read := func() (restoreView, error) {
				return parseRestore(f.RestoreSpec, "10", "binding", strings.ReplaceAll(raw, " ", "\t"), "", nil, f.Items...)
			}
			calls := 0
			run := func(args ...string) error {
				calls++
				if args[0] != "program" || args[3] != "-" || args[10] != "" {
					t.Fatal(args)
				}
				if mode == "partial" && calls == 2 {
					return errors.New("interrupted")
				}
				switch args[8] {
				case "tank/data@old":
					raw = strings.Replace(raw, strings.Split(baseRows, "\n")[2]+"\n", "", 1)
				case "tank/data/sub@old":
					if args[7] != "6" || args[9] != "7" || args[12] != "3" {
						t.Fatal(args)
					}
					raw = strings.Replace(raw, "\n"+strings.Split(childRows, "\n")[2], "", 1)
				case "tank/data@new":
					raw = strings.Replace(raw, newerRow, "", 1)
				default:
					t.Fatal(args)
				}
				if mode == "lost" {
					return errors.New("lost")
				}
				if mode == "outside" {
					raw = strings.Replace(raw, "snapshot 9", "snapshot 11", 1)
				}
				return nil
			}
			call := func() RestoreResult { return g.restore(f, "10", false, read, run) }
			f.Wake = call().Wake
			p := call()
			if p.Code != "preview" || call().Code != "expired" || len(p.Items) != 2 && mode != "single" {
				t.Fatal(p)
			}
			f.Wake = ""
			f.RestorePlan = p.RestorePlan
			f.Confirmed = true
			if call().Code != "invalid" {
				t.Fatal("L3")
			}
			f.ConfirmName = f.Source
			if mode == "replace" {
				raw = strings.Replace(raw, "7 3", "7 8", 1)
			}
			if mode == "drift" {
				raw = strings.Replace(raw, "8 5", "8 3", 1)
			}
			got := call()
			if call().Code != "expired" {
				t.Fatal("replay")
			}
			switch mode {
			case "replace", "drift":
				if got.Code != "changed" || calls != 0 {
					t.Fatal(got)
				}
			case "partial":
				if got.Code != "unknown" || got.Items[1].State != "deleted" || got.Items[0].State != "unknown" {
					t.Fatal(got)
				}
			case "lost", "outside":
				if got.Code != "unknown" || calls != 1 || got.Items[0].State != "skipped" {
					t.Fatal(got)
				}
			default:
				if got.Code != "ok" || calls != len(p.Items) || !strings.Contains(raw, other) || !strings.Contains(raw, "tank/other@new") || mode != "batch" && !strings.Contains(raw, newerRow) {
					t.Fatal(got, raw)
				}
			}
			f.Confirmed = false
			f.ConfirmName = ""
			f.Review = true
			before := calls
			f.Wake = call().Wake
			r := call()
			if r.Code != "unknown" || before != calls || mode == "replace" && r.Items[1].State != "replaced" || mode == "lost" && r.Items[1].State != "missing" {
				t.Fatal(r)
			}
		})
	}
}
func TestSnapshotDeleteProtection(t *testing.T) {
	f := restoreFixture("delete")
	for _, name := range []string{f.Source, "other@s", "tank/data@bad@s"} {
		f.Additional = []string{name}
		if f.Valid() {
			t.Fatal(name)
		}
	}
	f.Additional = nil
	for _, dep := range []string{"1 off -", "- off -", "0 on -", "0 off tank/clone", "3", f.Source} {
		raw := baseRows
		ids := map[string]string{}
		if strings.Contains(dep, " ") {
			raw = strings.Replace(raw, "0 off -", dep, 1)
		} else {
			ids[dep] = "protected"
		}
		v, e := parseRestore(f.RestoreSpec, "10", "binding", strings.ReplaceAll(raw, " ", "\t"), "", ids)
		if e != nil || !v.blocked {
			t.Fatal(dep, v, e)
		}
	}
}
