package disks

import (
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func TestPoolProtection(t *testing.T) {
	roots := map[string]string{"8:1": "sda", "8:17": "sdb"}
	members := map[string]bool{"sdb": true}
	root := "1 0 8:1 / / rw - ext4 /dev/sda1 rw"
	if !protectedLayout(root, roots, members) {
		t.Fatal("isolated pool")
	}
	for _, line := range []string{"2 1 8:17 / /boot rw - ext4 /dev/sdb1 rw", "2 1 0:55 / /usr rw - zfs tank/root rw", "2 1 254:1 / /var rw - ext4 /dev/dm-0 rw", "incomplete"} {
		if protectedLayout(root+"\n"+line, roots, members) {
			t.Fatal(line)
		}
	}
	members["sda"] = true
	if protectedLayout(root, roots, members) {
		t.Fatal("system disk")
	}
}

func TestFreeFstab(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/data"
	for _, p := range []string{path, dir + "/other"} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(dir, dir+"/alias"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, dir+"/link"); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{path, dir, path + "/child", dir + "//data", dir + "/./data", dir + "/other/../data", dir + "/alias/data", dir + "/link", dir + "/missing", dir + "/d\\141ta", dir + "\\057data"} {
		if freeFstab(path, "UUID=x "+target+" ext4 defaults 0 2", "") {
			t.Fatal(target)
		}
	}
	tab := "UUID=x / ext4 defaults 0 1\n/dev/vda2 none swap sw 0 0\nUUID=b " + dir + "/other ext4 defaults 0 2"
	if !freeFstab(path, tab, "") {
		t.Fatal("unrelated entry")
	}
	if freeFstab(path, tab, "1 2 8:1 / "+dir+" rw - ext4 /dev/vda1 rw") {
		t.Fatal("crossed mount")
	}
}

func TestSwapEvidence(t *testing.T) {
	const header = "Filename  Type Size Used Priority"
	const active = header + "\n/dev/vda2 partition 1024 0 -2"
	const tab = "/dev/vda2 none swap sw 0 0"
	seq := "1"
	identify := func(path string) string {
		if path == "/dev/vda2" {
			return path + ":vda:" + seq + ":252:2"
		}
		return ""
	}
	id, ok := swapEvidence(active, tab, identify)
	if !ok || id == "" {
		t.Fatal("unrelated direct swap")
	}
	if next, ok := swapEvidence(strings.Replace(active, " 0 ", " 50 ", 1), tab, identify); !ok || next != id {
		t.Fatal("usage")
	}
	for _, v := range []string{"", "Filename", header + "\n/dev/sda2 partition 1024 0 -2", header + "\n/dev/dm-0 partition 1024 0 -2", header + "\n/swapfile file 1024 0 -2", active + " extra", header + "\n/dev/vda2 partition 1024 2048 -2"} {
		if _, ok := swapEvidence(v, tab, identify); ok {
			t.Fatal(v)
		}
	}
	if _, ok := swapEvidence(header, "/dev/sda2 none swap sw 0 0", identify); ok {
		t.Fatal("unverified swap")
	}
	if next, ok := swapEvidence(header, tab, identify); !ok || next == id {
		t.Fatal("deactivated")
	}
	seq = "2"
	if next, ok := swapEvidence(active, tab, identify); !ok || next == id {
		t.Fatal("instance replaced")
	}
}

func TestMemberInstance(t *testing.T) {
	inv := Inventory{Items: []Disk{
		{Name: "sda", Sequence: "1", Nodes: []Node{{Name: "sda1", Kind: "partition"}}},
		{Name: "sdb", Sequence: "2", Identity: "known", Fingerprint: "original", State: "online", Nodes: []Node{{Name: "sdb", Kind: "disk"}}},
	}}
	f := fstest.MapFS{
		"etc/fstab":                file(""),
		"proc/self/mountinfo":      file("1 2 8:1 / / rw - ext4 /dev/sda1 rw"),
		"proc/swaps":               file("Filename Type Size Used Priority"),
		"sys/class/block/sda1/dev": file("8:1"), "sys/block/sda/sda1/dev": file("8:1"),
		"sys/class/block/sdb/dev": file("8:16"), "sys/block/sda/diskseq": file("1"), "sys/block/sdb/diskseq": file("2"),
	}
	check := func() (string, bool) {
		id, err := poolDevices(f, inv, map[string]bool{"sdb": true})
		return id, err == nil
	}
	first, ok := check()
	if !ok {
		t.Fatal("verified pool member")
	}
	inv.Items[1].Fingerprint = "replaced"
	if next, ok := check(); !ok || next == first {
		t.Fatal("missing stable identity")
	}
	inv.Items[1].Fingerprint = "original"
	f["sys/block/sdb/diskseq"] = file("3")
	if _, ok := check(); ok {
		t.Fatal("old instance")
	}
	inv.Items[1].Sequence = "3"
	if next, ok := check(); !ok || next == first {
		t.Fatal("missing sequence")
	}
	delete(f, "sys/block/sda/diskseq")
	if _, ok := check(); ok {
		t.Fatal("unknown system instance")
	}
}
