package zfs

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDatasetTree(t *testing.T) {
	for _, value := range []string{"lz4", "gzip"} {
		records := map[string]any{}
		for _, name := range []string{"tank", "tank/a", "tank/a/b", "tank/a/c", "tank/a-2"} {
			source, from, compression := "INHERITED", "tank", value
			switch name {
			case "tank":
				source, from = "LOCAL", "-"
			case "tank/a/c":
				source, from, compression = "LOCAL", "-", "off"
			case "tank/a-2":
				from = "tank/private"
			}
			prop := func(v, s, f string) any {
				return map[string]any{"value": v, "source": map[string]string{"type": s, "data": f}}
			}
			properties := map[string]any{"compression": prop(compression, source, from), "mountpoint": prop("/private", "LOCAL", "-")}
			for _, key := range []string{"used", "referenced", "available", "reservation", "quota", "recordsize", "readonly", "sync", "atime"} {
				properties[key] = prop("0", "DEFAULT", "-")
			}
			records[name] = map[string]any{"name": name, "type": "FILESYSTEM", "properties": properties}
		}
		records["tank/bad"] = false
		records["tank/vol"] = map[string]any{"name": "tank/vol", "type": "VOLUME", "properties": map[string]any{"used": false, "volsize": map[string]string{"value": "8192"}}}
		raw, _ := json.Marshal(map[string]any{"datasets": records})
		for _, admin := range []bool{false, true} {
			var out Datasets
			out.add(raw, "tank", admin)
			if !out.Partial || len(out.Items) != 6 {
				t.Fatal(out)
			}
			data, _ := json.Marshal(out)
			if strings.Contains(string(data), "/private") != admin || strings.Contains(string(data), "tank/private") {
				t.Fatal(string(data))
			}
			for i, d := range out.Items {
				if i == 5 {
					if d.Kind != "volume" || d.Used != nil {
						t.Fatal(d)
					}
					continue
				}
				if d.Used == nil || *d.Used != 0 || d.Properties[0].Source != "default" {
					t.Fatal(d)
				}
				p := d.Properties[2]
				switch i {
				case 2:
					if d.Name != "tank/a/b" || p.Value != value || p.From != "tank" || p.Source != "inherited" {
						t.Fatal(d)
					}
				case 3:
					if p.Value != "off" || p.Source != "local" {
						t.Fatal(d)
					}
				case 4:
					if p.Source != "unknown" || p.From != "" {
						t.Fatal(d)
					}
				}
			}
		}
	}
}

func TestAvoidDatasetWake(t *testing.T) {
	for _, tc := range []struct {
		kind, disk, rot string
		want            bool
	}{
		{"disk", "sda", "0\n", true}, {"disk", "sda", "1\n", false}, {"disk", "sda", "", false}, {"disk", "", "0\n", false}, {"file", "", "0\n", false}, {"unknown", "", "", false},
	} {
		p := Pool{Nodes: []Node{{Position: "data.0", Kind: "root"}, {Position: "data.0.0", Kind: tc.kind, Disk: tc.disk}}}
		if safePool(p, func(path string) ([]byte, error) {
			if path != "/sys/block/sda/queue/rotational" {
				t.Fatal(path)
			}
			return []byte(tc.rot), nil
		}) != tc.want {
			t.Fatal(tc)
		}
	}
}

func TestDatasetPoolRequiresCompleteBranches(t *testing.T) {
	read := func(string) ([]byte, error) { return []byte("0\n"), nil }
	root := Node{Position: "data.0", Kind: "root"}
	disk := Node{Position: "data.0.0", Kind: "disk", Disk: "sda"}
	for _, kind := range []string{"mirror", "raidz", "draid"} {
		branch := Node{Position: "data.0.1", Kind: kind}
		p := Pool{Nodes: []Node{root, disk, branch}}
		if safePool(p, read) {
			t.Fatalf("accepted empty %s beside SSD", kind)
		}
		p.Nodes = append(p.Nodes, Node{Position: "data.0.1.0", Kind: "disk", Disk: "sdb"})
		if safePool(p, read) {
			t.Fatalf("accepted incomplete %s beside SSD", kind)
		}
		p.Nodes = append(p.Nodes, Node{Position: "data.0.1.1", Kind: "disk", Disk: "sdc"})
		if !safePool(p, read) {
			t.Fatalf("rejected complete %s", kind)
		}
	}
	for _, nodes := range [][]Node{
		{root, {Position: "logs.0", Kind: "disk", Disk: "sda"}},
		{disk},
		{root, disk, disk},
		{root, disk, {Position: "data.0.2", Kind: "disk", Disk: "sdb"}},
		{root, disk, {Position: "data.0.1.0", Kind: "disk", Disk: "sdb"}},
		{root, disk, {Position: "data.0.0.0", Kind: "disk", Disk: "sdb"}},
	} {
		if safePool(Pool{Nodes: nodes}, read) {
			t.Fatalf("accepted invalid topology %+v", nodes)
		}
	}
}

func TestActiveStorageReads(t *testing.T) {
	pools := []Pool{}
	for i, name := range []string{"hdd", "broken", "unknown"} {
		pools = append(pools, Pool{Name: name, guid: []string{"1", "2", "3"}[i], Nodes: []Node{{Position: "data.0", Kind: "root"}, {Position: "data.0.0", Kind: "disk", Disk: name}}})
	}
	var data Datasets
	data.readPools(t.Context(), pools, false, func(p Pool) ([]byte, error) {
		if p.Name == "broken" {
			return nil, invalid
		}
		return []byte(strings.ReplaceAll(`{"datasets":{"tank":{"name":"tank","type":"FILESYSTEM","properties":{}}}}`, "tank", p.Name)), nil
	})
	if !data.Partial || len(data.Skipped) != 0 || len(data.Items) != 2 || data.Items[0].Name != "hdd" || data.Items[1].Name != "unknown" {
		t.Fatal(data)
	}
	inv := Inventory{Mode: "native", Available: true, Items: pools}
	for _, active := range []bool{true, false} {
		calls := 0
		replaced := pools[0]
		replaced.guid = "42"
		if canReadSnapshots(inv, replaced, active, nil) {
			t.Fatal("replaced pool")
		}
		result, err := readSnapshots(inv, active, func(p Pool) bool {
			return canReadSnapshots(inv, p, active, func(path string) ([]byte, error) {
				if strings.Contains(path, "hdd") {
					return []byte("1\n"), nil
				}
				return nil, invalid
			})
		}, func(p Pool) (string, error) {
			calls++
			if p.Name == "broken" {
				return "", invalid
			}
			return strings.ReplaceAll(snapshotRows, "tank", p.Name), nil
		})
		if err != nil || active && (calls != 3 || len(result.Items) != 4 || len(result.Failed) != 1 || result.Failed[0] != "broken") || !active && (calls != 0 || len(result.Skipped) != 3) {
			t.Fatal(active, calls, result, err)
		}
	}
}
