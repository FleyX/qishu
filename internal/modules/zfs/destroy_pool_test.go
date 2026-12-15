package zfs

import (
	"strings"
	"testing"
)

func TestDestroyScope(t *testing.T) {
	const raw = "demo\tfilesystem\t1\t-\t-\t-\t-\ndemo/sub\tfilesystem\t2\t-\t-\t-\t-\ndemo/sub@s\tsnapshot\t3\t0\toff\t-\t-"
	parse := func(v string) (*DestroyScope, string) { return destroyScope("demo", "100\t10", v) }
	s, v := parse(raw)
	if v == "" || len(s.Datasets) != 2 || len(s.Snapshots) != 1 {
		t.Fatal(s)
	}
	for _, bad := range []string{raw + "\n" + raw, strings.Replace(raw, "demo/sub@", "demo/missing@", 1), strings.Replace(raw, "\t3", "\t2", 1), strings.Replace(raw, "\t0", "\t1", 1), strings.Replace(raw, "off", "on", 1), strings.Replace(raw, "snapshot", "bookmark", 1), strings.Replace(raw, "filesystem", "volume", 1), strings.Replace(raw, "demo", "other", 1), raw + "\t"} {
		if _, rev := parse(bad); rev != "" {
			t.Fatal(bad)
		}
	}
	if _, rev := parse(strings.Replace(raw, "\t3", "\t4", 1)); rev == "" || rev == v {
		t.Fatal("same name replacement")
	}
}
func TestDestroyResult(t *testing.T) {
	q := Transfer{Name: "demo", ID: "7", Mode: "destroy"}
	const label = "    state: 2\n    pool_guid: 7\n    guid: 9\n        guid: 10\n    labels = 0 1 2 3 "
	for _, scenario := range []string{"complete", "export", "replacement", "active", "renamed", "missing", "partial", "disk", "conflict", "scan"} {
		t.Run(scenario, func(t *testing.T) {
			proof := transferProof{leaves: map[string]string{"a": "9"}, members: []func() bool{func() bool { return scenario != "disk" }}}
			var pools []TransferPool
			inv, raw := "scan", label
			switch scenario {
			case "scan":
				inv = ""
			case "active":
				pools = []TransferPool{{Name: "demo", ID: "7", Active: true}}
			case "renamed":
				pools = []TransferPool{{Name: "other", ID: "7"}}
			case "replacement":
				pools = []TransferPool{{Name: "demo", ID: "8", Active: true}}
			case "partial":
				raw = strings.TrimSuffix(label, "3 ")
			case "missing":
				raw = ""
			case "export":
				raw = strings.Replace(label, "state: 2", "state: 1", 1)
			case "conflict":
				raw = label + "\n    state: 0"
			}
			r := destroyResult(t.Context(), q, pools, inv, proof, func(string) (string, error) { return raw, nil })
			if (scenario == "complete") != (r.Code == "complete") {
				t.Fatal(r)
			}
		})
	}
}

func TestDestroyProtected(t *testing.T) {
	const raw = "demo@before\tsnapshot\t31\t0\toff\t-\t-"
	for key, want := range map[string]bool{"demo@old": true, "demo/sub@pending": true, "31": true, "other@before": false, "demo2@before": false} {
		if destroyProtected("demo", raw, map[string]string{key: "baseline"}) != want {
			t.Fatal(key)
		}
	}
}
