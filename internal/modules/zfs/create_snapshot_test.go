package zfs

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCreateSnapshot(t *testing.T) {
	const base = "tank\tfilesystem\t1\t1\t100\t10\t-\ntank/fs\tfilesystem\t2\t1\t100\t10\t-\ntank/fs/v\tvolume\t3\t1\t100\t10\t-\n"
	p := Pool{Name: "tank", guid: "8"}
	for _, scenario := range []string{"ok", "single", "volume", "conflict", "add", "remove", "replace", "pool", "expired", "txg", "marker", "partial", "broken", "interrupted", "wake"} {
		t.Run(scenario, func(t *testing.T) {
			var g SnapshotGrants
			f := SnapshotFrame{Owner: strings.Repeat("a", 64)}
			f.SnapshotSpec = SnapshotSpec{"tank", "manual", true}
			names := []string{"tank@manual", "tank/fs@manual", "tank/fs/v@manual"}
			if scenario == "single" {
				f.Recursive = false
				names = names[:1]
			}
			if scenario == "volume" {
				f.Dataset = "tank/fs/v"
				f.Recursive = false
				names = names[2:]
			}
			raw := base
			reads, writes := 0, 0
			read := func() (snapshotTree, error) { reads++; return parseSnapshotTree(p, raw) }
			execute := func(args []string) error {
				writes++
				if args[0] != "snapshot" || args[1] != "-o" || args[2] != "org.qishu:operation="+fingerprint(f.Version) || !slices.Equal(args[3:], names) {
					t.Fatal(args)
				}
				for i, name := range names {
					if i == 1 && scenario == "partial" {
						continue
					}
					txg, marker := "17", fingerprint(f.Version)
					if i == 1 && scenario == "txg" {
						txg = "18"
					}
					if i == 1 && scenario == "marker" {
						marker = "-"
					}
					raw += name + "\tsnapshot\t4" + string(rune('1'+i)) + "\t" + txg + "\t110\t0\t" + marker + "\n"
				}
				if scenario == "interrupted" {
					return invalid
				}
				return nil
			}
			safe := scenario != "wake"
			run := func() SnapshotResult { return g.run(f, p.guid, safe, read, execute) }
			preview := run()
			if !safe {
				if preview.Code != "wake" || reads != 0 {
					t.Fatal(preview)
				}
				f.Wake = preview.Wake
				preview = run()
				if run().Code != "expired" || reads != 1 {
					t.Fatal("wake replay")
				}
				f.Wake = ""
			}
			if preview.Code != "preview" || len(preview.Items) != len(names) || writes != 0 {
				t.Fatal(preview)
			}
			f.SnapshotPlan = preview.SnapshotPlan
			f.Confirmed = true
			want, count := "changed", 0
			switch scenario {
			case "conflict":
				raw += "tank/fs/v@manual\tsnapshot\t8\t3\t100\t0\t-\n"
				want = "conflict"
			case "add":
				raw += "tank/new\tfilesystem\t9\t1\t100\t10\t-\n"
			case "remove":
				raw = base[:strings.Index(base, "tank/fs/v")]
			case "replace":
				raw = strings.Replace(base, "volume\t3", "volume\t9", 1)
			case "pool":
				returnPool := g.run(f, "9", safe, read, execute)
				if returnPool.Code != "changed" || writes != 0 {
					t.Fatal(returnPool)
				}
				return
			case "expired":
				grant := g.tickets[f.Version]
				grant.until = time.Now()
				g.tickets[f.Version] = grant
				want = "expired"
			case "broken":
				raw = strings.Replace(base, "volume\t3", "volume\t1", 1)
				want = "unavailable"
			case "txg", "marker", "partial", "interrupted":
				want, count = "unknown", 1
			default:
				want, count = "ok", 1
			}
			out := run()
			if out.Code != want || writes != count || run().Code != "expired" {
				t.Fatal(out, writes)
			}
			if want == "ok" {
				for _, item := range out.Items {
					if item.State != "created" || !strings.HasSuffix(item.Evidence, ":17") {
						t.Fatal(item)
					}
				}
				f.Confirmed = false
				f.Review = true
				if safe {
					review := run()
					if review.Items[0].State != "unknown" || review.Items[0].Evidence == "" || writes != 1 {
						t.Fatal(review)
					}
				}
			}
			if scenario == "partial" && out.Items[1].State != "absent" {
				t.Fatal(out)
			}
		})
	}
}
