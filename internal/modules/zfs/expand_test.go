package zfs

import (
	"qishu/internal/modules/disks"
	"slices"
	"testing"
)

func TestExpansionEvidence(t *testing.T) {
	for _, mode := range []string{"add", "convert", "extend"} {
		t.Run(mode, func(t *testing.T) {
			q := PoolCreation{Mode: mode, PoolID: "12", Name: "tank", Groups: []PoolGroup{{"single", []PoolDisk{{"sda", fingerprint("new")}}}}, AllowWake: true}
			first := ExpansionGroup{"20", "single", []string{"old"}, []string{"20"}}
			if mode != "add" {
				q.Vdev = "20"
			}
			if mode == "extend" {
				first = ExpansionGroup{"20", "mirror", []string{"old", "peer"}, []string{"21", "22"}}
			}
			r := CreationReport{Size: 100, Progress: &Scan{Revision: "old", State: "NONE"}, Layout: []ExpansionGroup{first}}
			c := map[string]poolCandidate{"sda": {disks.Disk{Capacity: new(uint64(120))}, "/dev/disk/by-id/new", "proof"}}
			args := q.expansionPlan(&r, c)
			if !q.Valid() || !validCheck(r.Check) || slices.Contains(args, "-f") {
				t.Fatal(q, r, args)
			}
			q.Confirmed = true
			q.Ticket = fingerprint("ticket")
			q.Check = r.Check
			if !q.Valid() {
				t.Fatal(q)
			}
			q.AllowWake = false
			if q.Valid() {
				t.Fatal("wake")
			}
			if expansionResult(r, r.Check, true) != "unknown" {
				t.Fatal("unchanged")
			}
			if mode == "add" {
				if !slices.Equal(args, []string{"add", "tank", c["sda"].Path}) || r.Capacity != 120 || r.Tolerance != 0 {
					t.Fatal(args, r)
				}
				r.Layout = append(r.Layout, ExpansionGroup{"23", "single", []string{"new"}, []string{"23"}})
				if expansionResult(r, r.Check, true) != "unknown" {
					t.Fatal("no growth")
				}
				r.Size = 210
			} else {
				if !slices.Equal(args, []string{"attach", "tank", first.Leaves[0], c["sda"].Path}) || r.Capacity != 0 || r.Tolerance != len(first.Leaves) {
					t.Fatal(args, r)
				}
				g := &r.Layout[0]
				g.Kind = "mirror"
				if mode == "convert" {
					g.ID = "24"
				}
				g.Members = append(g.Members, "new")
				g.Leaves = append(g.Leaves, "23")
				r.Progress = &Scan{Revision: "new", Kind: "RESILVER", Started: 2, Ended: 3}
				for state, want := range map[string]string{"SCANNING": "running", "CANCELED": "failed", "FINISHED": "unknown"} {
					r.Progress.State = state
					if expansionResult(r, r.Check, true) != want {
						t.Fatal(state)
					}
				}
				r.Progress.State = "FINISHED"
				r.Progress.Errors = new(uint64(1))
				if expansionResult(r, r.Check, true) != "failed" {
					t.Fatal("errors")
				}
				r.Progress.Errors = new(uint64)
			}
			if expansionResult(r, r.Check, true) != "complete" || expansionResult(r, r.Check, false) != "unknown" {
				t.Fatal(r)
			}
			r.Layout[0].Leaves[0] = "999"
			if expansionResult(r, r.Check, true) != "unknown" {
				t.Fatal("replaced leaf")
			}
		})
	}
}

func TestExpansionReadOnly(t *testing.T) {
	q := PoolCreation{Name: "tank", Mode: "check", AllowWake: true, PoolID: "12", Check: fingerprint("layout") + ".-1.120." + fingerprint(0)}
	if !q.Valid() {
		t.Fatal(q)
	}
	q.Confirmed = true
	q.Ticket = fingerprint("ticket")
	if q.Valid() {
		t.Fatal("read with confirmation")
	}
	q.Mode = "add"
	q.Groups = []PoolGroup{{"log", []PoolDisk{{"sda", fingerprint("new")}}}}
	if q.Valid() {
		t.Fatal("auxiliary group")
	}
}

func TestExpansionLinks(t *testing.T) {
	top := topology{nodes: map[string]record{
		"a": {Kind: "disk", Name: "wwn-a", ID: "scsi-a-part1"},
		"b": {Kind: "disk", Name: "wwn-b", ID: "scsi-b-part1"},
	}}
	links := map[string]string{"wwn-a-part1": "sda", "scsi-a-part1": "sda", "wwn-b-part1": "sdb", "scsi-b-part1": "sdb"}
	resolve := func(id string) string { return links[id] }
	if !expansionMembers(top, resolve) {
		t.Fatal("stable")
	}
	links["wwn-b-part1"] = "sda"
	if expansionMembers(top, resolve) {
		t.Fatal("redirect")
	}
	links["scsi-b-part1"] = "sda"
	if expansionMembers(top, resolve) {
		t.Fatal("duplicate")
	}
}
