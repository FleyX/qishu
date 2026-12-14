package zfs

import (
	"fmt"
	"maps"
	"testing"
)

func TestRAIDZ1Replacement(t *testing.T) {
	const group = "data.0.0"
	q := Replacement{Pool: "tank", PoolID: "11", Member: "21", Position: group + ".1"}
	tree := topology{pool: record{Name: q.Pool, GUID: q.PoolID, State: "ONLINE", Config: "4"}, nodes: map[string]record{
		"data.0": {Name: q.Pool, Kind: "root", VdevGUID: q.PoolID, Class: "normal", Vdevs: []byte("{}"), State: "ONLINE"},
		group:    {Name: "raidz1-0", Kind: "raidz", VdevGUID: "12", Class: "normal", Vdevs: []byte("{}"), State: "ONLINE", Total: new(uint64(420 << 20))},
	}}
	disk := func(i int) record {
		name := fmt.Sprintf("scsi-d%d", i)
		return record{Name: name, ID: name + "-part1", Path: "/dev/disk/by-id/" + name + "-part1", Kind: "disk", Class: "normal", State: "ONLINE", VdevGUID: fmt.Sprint(20 + i), Required: new(uint64(150 << 20)), Read: new(uint64), Write: new(uint64), Checksum: new(uint64)}
	}
	for i := range 3 {
		tree.nodes[fmt.Sprintf("%s.%d", group, i)] = disk(i)
	}
	resolve := func(id string) string { return id }
	check := func(tree topology, want bool) {
		t.Helper()
		q.Revision = scan(tree.pool).Revision
		_, min, ok := tree.check(q, resolve)
		if ok != want || ok && min != 160<<20 {
			t.Fatalf("ok=%v minimum=%d", ok, min)
		}
	}
	check(tree, true)
	for _, state := range []string{"ONLINE", "DEGRADED"} {
		tree.pool.State = state
		for _, pos := range []string{"data.0", group, q.Position} {
			n := tree.nodes[pos]
			n.State = state
			if state == "DEGRADED" && pos == q.Position {
				n.State = "OFFLINE"
			}
			tree.nodes[pos] = n
		}
		check(tree, true)
		for _, change := range []struct {
			pos  string
			edit func(*record)
		}{
			{group, func(n *record) { n.Name = "raidz2-0" }},
			{group, func(n *record) { n.Name = "raidz3-0" }},
			{group, func(n *record) { n.Name = "raidz-0" }},
			{q.Position, func(n *record) { n.Required = nil }},
			{q.Position, func(n *record) { n.ID = "" }},
			{group + ".0", func(n *record) { n.State = "OFFLINE" }},
			{group + ".2", func(n *record) { n.Read = new(uint64(1)) }},
			{group + ".2", func(n *record) { n.Checksum = nil }},
		} {
			n := tree.nodes[change.pos]
			change.edit(&n)
			copyTree := topology{tree.pool, maps.Clone(tree.nodes)}
			copyTree.nodes[change.pos] = n
			check(copyTree, false)
		}
		for _, pos := range []string{group + ".3", "data.0.1"} {
			tree.nodes[pos] = disk(3)
			check(tree, false)
			delete(tree.nodes, pos)
		}
	}
	tree.pool.Stats = []byte(`{"function":"RESILVER","state":"SCANNING","start_time":"10"}`)
	tree.nodes[q.Position+".0"] = tree.nodes[q.Position]
	tree.nodes[q.Position+".1"] = disk(3)
	tree.nodes[q.Position] = record{Kind: "replacing", VdevGUID: "40"}
	proof, code := tree.evidence(q, disk(3).ID, resolve)
	if proof == "" || code != "running" {
		t.Fatal(code)
	}
	delete(tree.nodes, q.Position+".0")
	delete(tree.nodes, q.Position+".1")
	tree.nodes[q.Position] = disk(3)
	tree.pool.State = "ONLINE"
	for _, pos := range []string{"data.0", group} {
		n := tree.nodes[pos]
		n.State = "ONLINE"
		tree.nodes[pos] = n
	}
	status := func(want string) {
		t.Helper()
		current, code := tree.evidence(q, disk(3).ID, resolve)
		if got := verifiedReplacement(proof, current, code); got != want {
			t.Fatal(got, want)
		}
	}
	tree.pool.Stats = []byte(`{"function":"RESILVER","state":"FINISHED","start_time":"10","end_time":"20","errors":"1"}`)
	status("unknown")
	tree.pool.Stats = []byte(`{"function":"RESILVER","state":"FINISHED","start_time":"10","end_time":"20","errors":"0"}`)
	status("complete")
	tree.nodes[group+".0"] = disk(4)
	status("unknown")
}
