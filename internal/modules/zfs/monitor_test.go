package zfs

import (
	"encoding/json/v2"
	"strings"
	"testing"
)

func TestARC(t *testing.T) {
	const stats = "size 4 0\nc 4 1024\nhits 4 0\nmisses 4 1\n"
	a := parseARC(stats)
	if a.State != "ok" || *a.Size != 0 || *a.Hits != 0 || *a.Target != 1024 || *a.Misses != 1 {
		t.Fatal(a)
	}
	a = parseARC("size 4 0\nhits 4 3\nhits 4 9\nmisses 4 -1")
	if a.State != "partial" || a.Hits != nil || a.Misses != nil || a.Target != nil || *a.Size != 0 {
		t.Fatal(a)
	}
	if parseARC("size 4 unknown").State != "failed" || readARC(t.TempDir()).State != "failed" || readARC(t.TempDir()+"/absent").State != "unavailable" {
		t.Fatal("source state")
	}
}

func TestEventEvidence(t *testing.T) {
	const header = "TIME                           CLASS\n"
	const record = `Dec 13 2026 16:58:33.436000000 resource.fs.zfs.statechange
        class = "resource.fs.zfs.statechange"
        pool = "old-private"
        pool_guid = 0x10
        vdev_guid = 0xffffffffffffffff
        vdev_path = "/private"
        history_internal_str = "private"
        time = 0x6b1eceb9 0x19fcd500
        eid = 0x1

`
	if e := parseEvents(header); e.State != "ok" || len(e.Items) != 0 {
		t.Fatal(e)
	}
	for _, s := range []string{"", header + "invalid", header + strings.Replace(record, "0x6b1eceb9", "0x1", 1), header + strings.Replace(record, "        eid", "        pool_guid = 0x9\n        eid", 1)} {
		if e := parseEvents(s); e.State != "failed" {
			t.Fatal(e)
		}
	}
	unknown := strings.ReplaceAll(record, "resource.fs.zfs.statechange", "private")
	e := parseEvents(header + strings.Repeat(record, 201) + "broken\n\n" + unknown)
	if e.State != "partial" || len(e.Items) != 200 || e.Items[0].Class != "other" || e.Items[1].At != 1797181113436 || e.Items[1].Class != "resource.fs.zfs.statechange" {
		t.Fatal(e.State, len(e.Items))
	}
	inv, err := parse([]byte(`{"pools":{"new":{"name":"new","pool_guid":"16","state":"ONLINE","vdevs":{"new":{"name":"new","vdevs":{"x":{"name":"private","guid":"18446744073709551615"}}}}}}}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		field, replacement, state, pool string
		unlinked                        bool
	}{
		{"vdev_guid = 0xffffffffffffffff", "vdev_guid = broken", "partial", "new", true},
		{"vdev_guid = 0xffffffffffffffff", "vdev_guid", "partial", "new", true},
		{"vdev_guid = 0xffffffffffffffff", "vdev_guid =", "partial", "new", true},
		{"vdev_guid = 0xffffffffffffffff", "vdev_guid = 0x0", "partial", "new", true},
		{"pool_guid = 0x10", "pool_guid = 0x10000000000000000", "partial", "", true},
		{"pool_guid = 0x10", "pool_guid = invalid", "partial", "", true},
		{"        vdev_guid = 0xffffffffffffffff\n", "", "ok", "new", false},
	} {
		got := parseEvents(header + strings.Replace(record, tc.field, tc.replacement, 1))
		if got.State != tc.state || len(got.Items) != 1 {
			t.Fatalf("%q: %+v", tc.replacement, got)
		}
		item := associate(inv, got.Items)[0]
		if item.At != 1797181113436 || item.Class != "resource.fs.zfs.statechange" || item.Pool != tc.pool || item.Position != "" || item.Unlinked != tc.unlinked {
			t.Fatalf("%q: %+v", tc.replacement, item)
		}
	}
	reports := e.Items[:1]
	items := associate(inv, reports)
	if items[0].Pool != "new" || items[0].Position != "data.0.0" {
		t.Fatal(items)
	}
	for _, value := range []any{inv, items} {
		b, err := json.Marshal(value)
		if err != nil || strings.Contains(string(b), "private") || strings.Contains(string(b), "184467") || strings.Contains(string(b), "guid") {
			t.Fatalf("unsafe output %s %v", b, err)
		}
	}
	p := &inv.Items[0]
	p.Nodes = append(p.Nodes, p.Nodes[1])
	if item := associate(inv, reports)[0]; item.Position != "" || !item.Unlinked {
		t.Fatal("duplicate member")
	}
	inv.Items = append(inv.Items, *p)
	if associate(inv, reports)[0].Pool != "" {
		t.Fatal("duplicate pool")
	}
	inv.Items = inv.Items[:1]
	inv.Items[0].guid = "17"
	if associate(inv, reports)[0].Pool != "" {
		t.Fatal("replacement pool")
	}
}
