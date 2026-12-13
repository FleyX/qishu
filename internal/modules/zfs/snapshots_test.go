package zfs

import (
	"errors"
	"strings"
	"testing"
)

const rootRow = "tank\tfilesystem\t21\t1\t100\t2048\n"
const snapshotRows = rootRow + "tank@manual\tsnapshot\t41\t3\t101\t0\ntank/vol\tvolume\t22\t4\t102\t4096\ntank/vol@other\tsnapshot\t42\t5\t103\t1024\n"

func TestSnapshotEvidence(t *testing.T) {
	p := Pool{Name: "tank", guid: "11"}
	records := map[string]string{"11:21:41:3": "snapshotCreated", "11:22:42:5": "externalSnapshotCreated"}
	for _, tc := range []struct{ raw, origin string }{
		{snapshotRows, "qishu"},
		{strings.Replace(snapshotRows, "41", "43", 1), "unknown"},
		{strings.Replace(snapshotRows, "21", "23", 1), "unknown"},
	} {
		items, err := parseSnapshots(p, tc.raw)
		if err != nil || len(items) != 2 {
			t.Fatal(err, items)
		}
		Snapshots{Items: items}.Attribute(records, nil)
		if items[0].Origin != tc.origin || items[1].Origin != "external" || items[1].Used != 1024 || items[0].CreatedAt != 101000 || items[1].Dataset != "tank/vol" {
			t.Fatal(items)
		}
	}
	for _, bad := range []string{"", snapshotRows + rootRow, strings.Replace(snapshotRows, "tank@", "other@", 1), strings.Replace(snapshotRows, "1024", "-", 1), strings.Replace(snapshotRows, "tank/vol@", "tank/missing@", 1)} {
		if _, err := parseSnapshots(p, bad); err == nil {
			t.Fatal("accepted invalid inventory")
		}
	}
}
func TestSnapshotReadScope(t *testing.T) {
	inv := Inventory{Mode: "native", Available: true, Items: []Pool{{Name: "cold", guid: "1"}, {Name: "tank", guid: "2"}, {Name: "bad", guid: "3"}}}
	safe := func(p Pool) bool { return p.Name != "cold" }
	calls := 0
	list := func(p Pool) (string, error) {
		calls++
		switch p.Name {
		case "tank":
			return rootRow, nil
		case "cold":
			return strings.Replace(rootRow, "tank", "cold", 1), nil
		}
		return "", errors.New("private")
	}
	out, err := readSnapshots(inv, SnapshotPool{}, nil, safe, list)
	if err != nil || !out.Available || len(out.Items) != 0 || len(out.Failed) != 1 || len(out.Skipped) != 1 || calls != 2 {
		t.Fatal(out, err)
	}
	target := out.Skipped[0]
	allow := func() error { return nil }
	if v, e := readSnapshots(inv, target, allow, safe, list); e != nil || !v.Available || calls != 3 {
		t.Fatal(v, e)
	}
	if _, e := readSnapshots(inv, target, func() error { return invalid }, safe, list); e == nil || calls != 3 {
		t.Fatal("expired session")
	}
	inv.Items[0].guid = "4"
	if _, e := readSnapshots(inv, target, allow, safe, list); e == nil || calls != 3 {
		t.Fatal("replaced pool")
	}
	inv.Items = inv.Items[2:]
	if v, _ := readSnapshots(inv, SnapshotPool{}, nil, safe, list); v.Available {
		t.Fatal("failed read shown as empty")
	}
}

func TestProtectionPointsAtomic(t *testing.T) {
	p := Pool{Name: "a", guid: "8"}
	root := "a\tfilesystem\t1\t1\t0\t0\t-\t-\n"
	snap := "a@s\tsnapshot\t2\t2\t10\t0\t-\t"
	points := map[string]PointIdentity{}
	for _, bad := range []string{root + snap + "unknown", root + snap + "off\nbad", "a\tfilesystem\t1\t1\t0\t0\ttoken\t-"} {
		if _, err := collectPoints(p, bad, points); err == nil || len(points) != 0 {
			t.Fatal("partial pool")
		}
	}
	if _, err := collectPoints(p, root+snap+"off\na@old\tsnapshot\t3\t3\t20\t0\t-\ton", points); err != nil || points["a@s"].Created != 10000 || points["a"].TXG != "1" || len(points) != 2 {
		t.Fatal(points, err)
	}
}
