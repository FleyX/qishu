package zfs

import (
	"fmt"
	"strings"
	"testing"
)

func TestReplacementEligibility(t *testing.T) {
	p := record{Name: "tank", State: "DEGRADED", GUID: "12", Config: "7"}
	q := Replacement{Pool: p.Name, Revision: scan(p).Revision, AllowWake: true, Position: "data.0.0.0", Target: strings.Repeat("1", 64)}
	if !q.Valid() {
		t.Fatal(q)
	}
	for _, change := range []func(*Replacement){
		func(v *Replacement) { v.AllowWake = false },
		func(v *Replacement) { v.Position = "logs.0" },
		func(v *Replacement) { v.Target = "/dev/sda" },
		func(v *Replacement) { v.Confirmed = true },
		func(v *Replacement) { v.Member = "12" },
	} {
		v := q
		change(&v)
		if v.Valid() {
			t.Fatal(v)
		}
	}
	old := record{Name: "scsi-lost", Path: "/dev/disk/by-id/scsi-lost-part1", Class: "normal", Kind: "disk", VdevGUID: "30", ID: "scsi-lost-part1", Required: new(uint64(500 << 20)), State: "OFFLINE"}
	peer := record{Name: "scsi-peer", Path: "/dev/disk/by-id/scsi-peer-part1", Class: "normal", Kind: "disk", VdevGUID: "31", ID: "scsi-peer-part1", State: "ONLINE"}
	root := record{Name: "tank", VdevGUID: "12", Class: "normal", Kind: "root", State: "DEGRADED", Vdevs: []byte("{}")}
	group := record{VdevGUID: "13", Class: "normal", Kind: "mirror", State: "DEGRADED", Total: new(uint64(480 << 20)), Vdevs: []byte("{}")}
	check := func(want bool) {
		tree := topology{p, map[string]record{"data.0": root, "data.0.0": group, q.Position: old, "data.0.0.1": peer}}
		members, min, ok := tree.check(q, func(id string) string {
			if id == peer.ID {
				return "sdb"
			}
			return ""
		})
		if ok != want || ok && (!members["sdb"] || min != 510<<20) {
			t.Fatal(members, min, ok)
		}
	}
	check(true)
	for _, raw := range blockedReflows {
		p.Expansion = []byte(raw)
		q.Revision = scan(p).Revision
		check(false)
	}
	p.Expansion = nil
	q.Revision = scan(p).Revision
	for _, change := range []func(*record){
		func(n *record) { n.ID = peer.ID }, func(n *record) { n.VdevGUID = root.VdevGUID }, func(n *record) { n.VdevGUID = group.VdevGUID },
		func(n *record) { n.Whole = []byte("0") }, func(n *record) { n.Name += "-part1" }, func(n *record) { n.Path = "" }, func(n *record) { n.Class = "special" },
	} {
		prior := old
		change(&old)
		check(false)
		old = prior
	}
	for _, pos := range []string{"data.0.1", "data.0.0.2"} {
		extra := group
		extra.VdevGUID = "14"
		tree := topology{p, map[string]record{"data.0": root, "data.0.0": group, q.Position: old, "data.0.0.1": peer, pos: extra}}
		if tree.supported() {
			t.Fatal(pos)
		}
	}
	old.State = "ONLINE"
	check(false)
	old.State = "CANT_OPEN"
	check(true)
	old.VdevGUID = "31"
	check(false)
	old.VdevGUID = "30"
	peer.State = "FAULTED"
	check(false)
	peer.State = "ONLINE"
	for _, kind := range []string{"SCRUB", "RESILVER"} {
		p.Stats = []byte(`{"function":"` + kind + `","state":"SCANNING"}`)
		q.Revision = scan(p).Revision
		check(false)
	}
	p.Stats = nil
	check(false)
	q.Revision = scan(p).Revision
	old.Required = nil
	check(false)
}

func TestOtherPoolClaims(t *testing.T) {
	tree := topology{pool: record{Name: "tank", GUID: "11", State: "ONLINE", Config: "2"}}
	const pool = `{"pools":{"tank":{"name":"tank","pool_guid":"11","state":"ONLINE","txg":"2","vdevs":{}},"other":{"name":"other","pool_guid":"12","vdevs":{"d":{"name":"other","vdev_type":"disk","devid":"scsi-peer","path":"/dev/disk/by-id/scsi-peer"}}%s}}}`
	for _, group := range []string{"logs", "special", "dedup", "spares", "l2cache", "vdevs"} {
		member := `{"n":{"name":"d","state":"OFFLINE","vdev_type":"disk","devid":"scsi-target","path":"/dev/disk/by-id/scsi-target"}}`
		raw := fmt.Sprintf(pool, `,"`+group+`":`+member)
		if group == "vdevs" {
			raw = strings.Replace(fmt.Sprintf(pool, ""), "scsi-peer", "scsi-target", -1)
		}
		for _, disk := range []string{"sdc", "", "sdb"} {
			ok := noOtherOwner([]byte(raw), tree, "sdc", func(id string) string {
				if id == "scsi-peer" {
					return "sda"
				}
				return disk
			})
			if ok != (disk == "sdb") {
				t.Fatal(group, disk, ok)
			}
		}
	}
}

func TestReplacementEvidence(t *testing.T) {
	q := Replacement{Pool: "tank", PoolID: "11", Member: "33", Position: "data.0.0", Target: "fingerprint"}
	tree := topology{pool: record{Name: "tank", GUID: "11", State: "ONLINE", Config: "2"}, nodes: map[string]record{}}
	root := record{Name: "tank", Class: "normal", Kind: "root", VdevGUID: "11", Vdevs: []byte("{}")}
	disk := func(id, guid string) record {
		return record{Name: id, Class: "normal", Kind: "disk", VdevGUID: guid, State: "ONLINE", ID: id + "-part1", Path: "/dev/disk/by-id/" + id + "-part1"}
	}
	tree.nodes["data.0"] = root
	tree.nodes[q.Position] = record{Kind: "replacing", VdevGUID: "55"}
	tree.nodes[q.Position+".0"] = disk("scsi-old", "33")
	tree.nodes[q.Position+".1"] = disk("scsi-new", "44")
	tree.pool.Stats = []byte(`{"function":"RESILVER","state":"SCANNING","start_time":"10"}`)
	resolve := func(id string) string {
		if id == "scsi-unknown-part1" {
			return ""
		}
		if id == "scsi-old-part1" {
			return "sda"
		}
		return "sdc"
	}
	proof, code := tree.evidence(q, "sdc", resolve)
	if proof == "" || code != "running" {
		t.Fatal(proof, code)
	}
	delete(tree.nodes, q.Position+".0")
	delete(tree.nodes, q.Position+".1")
	tree.nodes[q.Position] = disk("scsi-new", "44")
	status := func(start int, want string) {
		tree.pool.Stats = []byte(fmt.Sprintf(`{"function":"RESILVER","state":"FINISHED","start_time":"%d","end_time":"30","errors":"0"}`, start))
		now, code := tree.evidence(q, "sdc", resolve)
		if got := verifiedReplacement(proof, now, code); got != want {
			t.Fatal(start, got, want)
		}
	}
	status(10, "complete")
	status(20, "unknown")
	tree.nodes["data.0.1"] = disk("scsi-old", "33")
	status(10, "unknown")
	tree.nodes["data.0.1"] = disk("scsi-unknown", "66")
	status(10, "unknown")
	tree.nodes["data.0.1"] = disk("scsi-alias", "66")
	status(10, "unknown")
	delete(tree.nodes, "data.0.1")
	tree.nodes[q.Position] = disk("scsi-new", "77")
	status(10, "unknown")
	if verifiedReplacement("", "", "complete") != "unknown" {
		t.Fatal("no evidence")
	}
}

func TestInitializationChecksEveryPool(t *testing.T) {
	resolve := func(id string) string { return "sdb" }
	for _, group := range []string{"logs", "special", "dedup", "spares", "l2cache", "vdevs"} {
		member := `{"d":{"name":"d","state":"OFFLINE","vdev_type":"disk","devid":"scsi-target","path":"/dev/disk/by-id/scsi-target"}}`
		raw := `{"pools":{"tank":{"name":"tank","pool_guid":"11","vdevs":` + member + `}}}`
		if group != "vdevs" {
			raw = `{"pools":{"tank":{"name":"tank","pool_guid":"11","vdevs":{"peer":{"name":"other","vdev_type":"disk","devid":"scsi-peer","path":"/dev/disk/by-id/scsi-peer"}},"` + group + `":` + member + `}}}`
		}
		for _, name := range []string{"sdb", "sdc"} {
			ok := noOtherOwner([]byte(raw), topology{}, name, func(id string) string {
				if id == "scsi-peer" {
					return "sda"
				}
				return resolve(id)
			})
			if ok != (name == "sdc") {
				t.Fatal(group, name)
			}
		}
	}
}

func TestInitializationTopology(t *testing.T) {
	raw := `{"pools":{"pool":{"pool_guid":"1","alloc_space":"12","vdevs":{"disk":{"guid":"2","state":"ONLINE","read_errors":"0"}}}}}`
	base := initializationTopology([]byte(raw))
	if base == "" || base != initializationTopology([]byte(strings.NewReplacer("12", "13", "0", "4").Replace(raw))) {
		t.Fatal("dynamic counters")
	}
	for _, field := range []string{"ONLINE", "disk", "vdevs", "2", "1"} {
		if base == initializationTopology([]byte(strings.ReplaceAll(raw, field, "changed"))) {
			t.Fatal(field)
		}
	}
}
