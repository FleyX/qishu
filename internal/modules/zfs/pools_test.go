package zfs

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"qishu/internal/modules/disks"
)

func TestDegraded(t *testing.T) {
	const status = `{"pools":{"tank":{"name":"tank","state":"DEGRADED","errors":"private","vdevs":{
"tank":{"name":"tank","state":"DEGRADED","total_space":"8192","alloc_space":"2048","read_errors":"0","vdevs":{
"mirror-0":{"name":"mirror-0","state":"DEGRADED","vdev_type":"mirror","write_errors":"1","vdevs":{
"z":{"name":"/dev/sda1","state":"CANT_OPEN","vdev_type":"disk","devid":"ata-private","checksum_errors":"9"},
"a":{"name":"/dev/disk/by-id/ata-private","state":"ONLINE","vdev_type":"disk","devid":"ata-private"},
"b":{"name":"/dev/sda1","state":"ONLINE","vdev_type":"disk"}
}}}}},"spares":{"x":{"name":"private","vdev_type":"disk","state":"AVAIL"}}}}}`
	calls := 0
	resolve := resolver(t.Context(), disks.New("mock"), func(path string) (string, error) {
		calls++
		if path != "/dev/disk/by-id/ata-private" {
			t.Fatal(path)
		}
		return "../../sda1", nil
	})
	inv, err := parse([]byte(status), resolve)
	if err != nil {
		t.Fatal(err)
	}
	p := inv.Items[0]
	n := p.Nodes
	if *p.Capacity != 8192 || *p.Allocated != 2048 || len(n) != 6 || *n[0].Read != 0 || *n[1].Write != 1 || *n[2].Checksum != 9 || n[2].Position != "data.0.0.0" || n[2].State != "CANT_OPEN" || n[2].Disk != "" || n[3].Disk != "sda" || n[4].Disk != "" || n[5].Position != "spares.0" || calls != 2 {
		t.Fatalf("%+v", p)
	}
	b, _ := json.Marshal(inv)
	for _, secret := range []string{"private", "/dev", "fingerprint", "sda1"} {
		if strings.Contains(string(b), secret) {
			t.Fatal(string(b))
		}
	}
}

func TestStatus(t *testing.T) {
	for _, s := range []string{`{}`, `{"pools":null}`, `{"pools":{"tank":{"name":"tank","state":"ONLINE"}}}`, `{"pools":{}}` + "bad"} {
		if _, err := parse([]byte(s), nil); err == nil {
			t.Fatal(s)
		}
	}
	inv, err := parse([]byte(`{"pools":{}}`), nil)
	if err != nil || !inv.Available || len(inv.Items) != 0 {
		t.Fatal(inv, err)
	}
	inv, err = parse([]byte(`{"pools":{"tank":{"name":"tank","state":"ONLINE","vdevs":{"tank":{"name":"tank","state":"ONLINE","total_space":"1024"}}}}}`), nil)
	if err != nil || *inv.Items[0].Allocated != 0 || inv.Items[0].Nodes[0].Read != nil {
		t.Fatal(inv, err)
	}
}

func TestChangingLink(t *testing.T) {
	calls := 0
	resolve := resolver(t.Context(), disks.New("mock"), func(string) (string, error) {
		calls++
		if calls == 1 {
			return "../../sda1", nil
		}
		return "../../sdb1", nil
	})
	if resolve("ata-../private") != "" || resolve("ata-test") != "" || calls != 2 {
		t.Fatal(calls)
	}
}

func TestResolverDirectPartitionsOnly(t *testing.T) {
	read := func(context.Context, bool) (disks.Inventory, error) {
		inv := disks.Inventory{}
		for _, name := range []string{"sda", "sdb"} {
			inv.Items = append(inv.Items, disks.Disk{Name: name, State: "online", Identity: "known", Nodes: []disks.Node{
				{Name: name, Kind: "disk", Targets: []string{name + "1", "ambiguous"}},
				{Name: name + "1", Kind: "partition", Targets: []string{"md0"}},
				{Name: "md0", Kind: "logical", Targets: []string{"md0p1"}},
				{Name: "md0p1", Kind: "partition", Targets: []string{"dm-0"}},
				{Name: "dm-0", Kind: "logical", Targets: []string{"dm-0p1"}},
				{Name: "dm-0p1", Kind: "partition"},
				{Name: "ambiguous", Kind: "partition"},
			}})
		}
		return inv, nil
	}
	resolve := resolver(t.Context(), read, func(path string) (string, error) {
		return "../../" + strings.TrimPrefix(path, "/dev/disk/by-id/ata-"), nil
	})
	for target, want := range map[string]string{"sda": "sda", "sdb1": "sdb", "md0": "", "md0p1": "", "dm-0p1": "", "ambiguous": ""} {
		if got := resolve("ata-" + target); got != want {
			t.Errorf("%s: got %q, want %q", target, got, want)
		}
	}
}

func TestPoolBranches(t *testing.T) {
	const status = `{"output_version":{"command":"zpool status","vers_major":0,"vers_minor":1},"pools":{
 "test":{"name":"test","state":"ONLINE","vdevs":{"test":{"name":"test","vdev_type":"root","state":"ONLINE","vdevs":{
 "mirror-0":{"name":"mirror-0","vdev_type":"mirror","state":"ONLINE","vdevs":{
 "a":{"name":"a","vdev_type":"file","state":"ONLINE"},"b":{"name":"b","vdev_type":"file","state":"ONLINE"}}}}}},
 "dedup":{"mirror-3":{"name":"mirror-3","vdev_type":"mirror","state":"ONLINE","vdevs":{"d":{"name":"d","vdev_type":"file","state":"ONLINE"},"e":{"name":"e","vdev_type":"file","state":"ONLINE"}}}},
 "special":{"mirror-2":{"name":"mirror-2","vdev_type":"mirror","state":"ONLINE","vdevs":{"t":{"name":"t","vdev_type":"file","state":"ONLINE"},"u":{"name":"u","vdev_type":"file","state":"ONLINE"}}}},
 "logs":{"l":{"name":"l","vdev_type":"file","state":"ONLINE"}},
 "l2cache":{"c":{"name":"c","vdev_type":"file","state":"ONLINE"}},
 "spares":{"s":{"name":"s","vdev_type":"file","state":"AVAIL"}}}}}`
	inv, err := parse([]byte(status), nil)
	if err != nil {
		t.Fatal(err)
	}
	var positions []string
	for _, n := range inv.Items[0].Nodes {
		positions = append(positions, n.Position)
	}
	if strings.Join(positions, " ") != "data.0 data.0.0 data.0.0.0 data.0.0.1 logs.0 special.0 special.0.0 special.0.1 dedup.0 dedup.0.0 dedup.0.1 l2cache.0 spares.0" {
		t.Fatal(positions)
	}
}
