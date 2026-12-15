package zfs

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestGrowthEvidence(t *testing.T) {
	for _, kind := range []string{"single", "mirror", "raidz1", "raidz2", "raidz3"} {
		for _, mode := range []string{"replace", "widen"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				n := minimum[kind]
				old := ExpansionGroup{"10", kind, []string{"a", "b", "c", "d"}[:n], []string{"11", "12", "13", "14"}[:n]}
				if kind == "single" {
					old.ID = "11"
				}
				r := CreationReport{Size: 200, Progress: &Scan{Started: 1}, Layout: []ExpansionGroup{old}}
				q := PoolCreation{Name: "tank", PoolID: "2", Vdev: old.Leaves[n-1], Mode: mode, AllowWake: true, Groups: []PoolGroup{{"single", []PoolDisk{{"sda", fingerprint("new")}}}}}
				op := "replace"
				if mode == "widen" {
					op = "attach"
					q.Vdev = old.ID
				}
				path := "/dev/disk/by-id/new"
				args := q.expansionPlan(&r, map[string]poolCandidate{"sda": {Path: path}})
				if mode == "widen" && (kind == "single" || kind == "mirror") {
					if args != nil {
						t.Fatal(args)
					}
					return
				}
				if !q.Valid() || !slices.Equal(args, []string{op, "tank", q.Vdev, path}) || !validCheck(r.Check) || r.Tolerance != n-1 {
					t.Fatal(args, r)
				}
				q.Confirmed = true
				q.Check = r.Check
				q.Ticket = fingerprint("ticket")
				if !q.Valid() {
					t.Fatal(q)
				}
				q.AllowWake = false
				if q.Valid() {
					t.Fatal("wake")
				}
				s := &Scan{Revision: "scan", Kind: "RESILVER", State: "FINISHED", Started: 2, Ended: 3, Errors: new(uint64)}
				r.Progress = s
				check := func(want string) {
					t.Helper()
					if got := expansionResult(r, r.Check, true); got != want {
						t.Fatalf("%s want %s", got, want)
					}
				}
				check("unknown")
				g := &r.Layout[0]
				if mode == "replace" {
					g.Members[n-1] = "new"
					g.Leaves[n-1] = "99"
					if kind == "single" {
						g.ID = "99"
					}
					r.Replacing = q.Vdev
					check("unknown")
					s.State = "SCANNING"
					check("running")
					r.Replacing = "100"
					check("unknown")
					r.Replacing = ""
				} else {
					g.Members = append(g.Members, "new")
					g.Leaves = append(g.Leaves, "99")
					s.Kind = "RAIDZ"
					s.reflowIndex = "0"
					check("unknown")
					r.Size++
					s.reflowIndex = "1"
					check("unknown")
					s.reflowIndex = "0"
				}
				for state, want := range map[string]string{"CANCELED": "failed", "SCANNING": "running", "PAUSED": "running", "FINISHED": "complete", "UNKNOWN": "unknown"} {
					s.State = state
					if mode == "replace" && (state == "SCANNING" || state == "PAUSED") {
						r.Replacing = q.Vdev
					} else {
						r.Replacing = ""
					}
					check(want)
				}
				s.State = "FINISHED"
				s.Started = 1
				check("unknown")
				s.Started = 2
				g.Members[0] = "other"
				check("unknown")
			})
		}
	}
}

func TestReflow(t *testing.T) {
	for _, raw := range []string{"null", "{}", `{"state":"FINISHED","start_time":"3"}`} {
		if reflow(record{Expansion: json.RawMessage(raw)}).Idle() {
			t.Fatal(raw)
		}
	}
	p := record{Expansion: json.RawMessage(`{"state":"SCANNING","start_time":"3","end_time":"0","expanding_vdev":"0","reflowed":"19","to_reflow":"50","waiting_for_resilver":"1"}`)}
	s := reflow(p)
	if s.Idle() || s.State != "PAUSED" || *s.Examined != 19 || *s.Total != 50 {
		t.Fatal(s)
	}
}

func TestGrowthInput(t *testing.T) {
	prefix := fingerprint("layout") + ".0.123." + fingerprint(0)
	for _, suffix := range []string{".expand", ".0", ".-1.10", ".0.0", ".65536.10", ".widen.1", ".widen.extra.more"} {
		if validCheck(prefix + suffix) {
			t.Fatal(suffix)
		}
	}
	for _, mode := range []string{"replace", "widen"} {
		q := PoolCreation{Mode: mode, Name: "tank", Vdev: "12", PoolID: "10", AllowWake: true, Groups: []PoolGroup{{"single", []PoolDisk{{"sda", fingerprint("a")}, {"sdb", fingerprint("b")}}}}}
		if q.Valid() {
			t.Fatal("multiple disks")
		}
		q.Groups[0].Members = q.Groups[0].Members[:1]
		q.Vdev = "raidz1-0"
		if q.Valid() {
			t.Fatal("unstable target")
		}
	}
}

func TestExpansionRequired(t *testing.T) {
	n := record{Name: "raidz2-1", VdevGUID: "10", Vdevs: json.RawMessage(`{"a":{"name":"a","rep_dev_size":"100"},"b":{"name":"b","rep_dev_size":"120"}}`)}
	top := topology{nodes: map[string]record{"data.0.1": n}}
	if expansionRequired(top, "10", true) != 120 {
		t.Fatal("largest requirement")
	}
	n.Name = "raidz2-2"
	top.nodes["data.0.1"] = n
	if expansionRequired(top, "10", true) != 0 {
		t.Fatal("wrong slot")
	}
	n.Name = "raidz2-1"
	n.Vdevs = json.RawMessage(`{"a":{"name":"a","rep_dev_size":"100"},"b":{"name":"b"}}`)
	top.nodes["data.0.1"] = n
	if expansionRequired(top, "10", true) != 0 {
		t.Fatal("missing size")
	}
}

var blockedReflows = []string{
	`{"state":"SCANNING","start_time":"3","expanding_vdev":"0","waiting_for_resilver":"0"}`,
	`{"state":"SCANNING","start_time":"3","expanding_vdev":"0","waiting_for_resilver":"1"}`,
	`null`, `{}`,
	`{"state":"FINISHED","start_time":"3","expanding_vdev":"0","waiting_for_resilver":"0","reflowed":"50","to_reflow":"50"}`,
	`{"state":"FINISHED","start_time":"3","end_time":"4","expanding_vdev":"0","waiting_for_resilver":"0"}`,
	`{"state":"FINISHED","start_time":"3","end_time":"4","expanding_vdev":"0","waiting_for_resilver":"1","reflowed":"50","to_reflow":"50"}`,
	`{"state":"FINISHED","start_time":"3","end_time":"4","expanding_vdev":"0","waiting_for_resilver":"0","reflowed":"49"}`,
}

func TestReflowBlocksTransferKeysAndScrub(t *testing.T) {
	p := TransferPool{Name: "tank", ID: "12", Readonly: "off"}
	tree := topology{pool: record{Name: p.Name, GUID: p.ID, State: "ONLINE", Config: "7"}}
	id := tree.identity()
	before := scan(tree.pool)
	if !tree.idleTarget(p, id) {
		t.Fatal("idle")
	}
	for _, raw := range blockedReflows {
		tree.pool.Expansion = []byte(raw)
		s := scan(tree.pool)
		if s.Idle() || s.Revision == before.Revision || s.State != "NONE" || transferIdle(tree.pool, "off") || tree.idleTarget(p, id) || transferIdle(record{Expansion: tree.pool.Expansion}, "on") {
			t.Fatal(raw)
		}
	}
	tree.pool.Expansion = []byte(`{"state":"FINISHED","start_time":"3","end_time":"4","expanding_vdev":"0","waiting_for_resilver":"0","reflowed":"50","to_reflow":"50"}`)
	if !tree.idleTarget(p, id) {
		t.Fatal("finished")
	}
	finished := scan(tree.pool)
	tree.pool.Expansion = []byte(`{"state":"FINISHED","start_time":"3","end_time":"4","expanding_vdev":"0","waiting_for_resilver":"0","reflowed":"50","to_reflow":"90"}`)
	if !tree.idleTarget(p, id) || scan(tree.pool).Revision != finished.Revision {
		t.Fatal("allocation changed after reflow")
	}
}

func TestGrowthRejectsEmptyMembers(t *testing.T) {
	for _, mode := range []string{"replace", "widen"} {
		q := PoolCreation{Mode: mode, Groups: []PoolGroup{{Kind: "single"}}}
		if q.expansionPlan(nil, nil) != nil {
			t.Fatal(mode)
		}
	}
}
