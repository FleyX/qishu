package disks

import (
	"encoding/json/v2"
	"os"
	"strings"
	"syscall"
	"testing"
)

func TestMountBoundary(t *testing.T) {
	q := MountRequest{Action: "mount", Device: "sdb1", Path: "/mnt/data"}
	if !q.Valid() {
		t.Fatal(q)
	}
	for _, p := range []string{"/mnt", "/srv/", "/etc/data", "/mnt/../etc", "/mnt/a/../b", "/mnt//data", "/mnt/a\n", "/mnt/x;bad"} {
		q.Path = p
		if q.Valid() {
			t.Fatal(p)
		}
	}
	q.Path = "/srv/data"
	if Mount(t.Context(), q, false).Code != "unsafe" {
		t.Fatal("privilege bypass")
	}
	q.Confirmed = true
	if q.Valid() {
		t.Fatal("confirmation without preview")
	}
	q.Version = strings.Repeat("a", 64)
	if !q.Valid() {
		t.Fatal(q)
	}
	dir := t.TempDir()
	if !empty(dir) {
		t.Fatal("empty directory")
	}
	if e := os.Symlink(dir, dir+"/alias"); e != nil {
		t.Fatal(e)
	}
	if empty(dir) || safeDir(dir+"/alias") {
		t.Fatal("unsafe directory")
	}
}
func TestMountProtection(t *testing.T) {
	roots := map[string]string{"8:1": "sda", "8:2": "sda", "8:17": "sdb"}
	for _, tc := range []struct {
		root  string
		allow bool
	}{
		{"8:1 / / rw - ext4 /dev/sda1 rw", true},
		{"253:1 / / rw - ext4 /dev/dm-1 rw", false},
		{"0:1 / / rw - zfs pool/root rw", false},
		{"8:1 / / rw - ext4 /dev/sda1 rw\n2 1 8:17 / /boot rw - xfs /dev/sdb1 rw", false},
		{"8:1 / / rw - ext4 /dev/sda1 rw\n2 1 8:17 /dir /mnt/data rw - xfs /dev/sdb1 rw", false},
	} {
		s := snapshot{mounts: "1 0 " + tc.root, items: []Volume{{parent: "sda", dev: "8:2", Writable: true}, {parent: "sdb", dev: "8:17", Type: "xfs", Writable: true}}}
		s.protect(roots)
		if s.items[0].Writable || (!s.partial && s.items[1].Writable) != tc.allow {
			t.Fatal(tc, s)
		}
	}
}
func TestMountReview(t *testing.T) {
	for _, typ := range []string{"ext4", "xfs"} {
		v := Volume{Device: "sdb1", Type: typ, id: "private-uuid", dev: "8:17", Fingerprint: "digest", seq: "31", Writable: true, Boot: "none"}
		q := MountRequest{Action: "mount", Device: v.Device, Path: "/srv/data"}
		if !q.matches(v) {
			t.Fatal(v)
		}
		s := snapshot{}
		token := s.version(q, v, 1, 2)
		changed := v
		changed.seq = "32"
		if token == s.version(q, changed, 1, 2) || token == s.version(q, v, 1, 3) {
			t.Fatal("stale identity")
		}
		s.fstab = "external change"
		if token == s.version(q, v, 1, 2) {
			t.Fatal("stale configuration")
		}
		current := v
		current.Current = q.Path
		s.items = []Volume{current}
		if out := reconcile(q, v, s, nil); out.Code != "ok" {
			t.Fatal(out)
		}
		q.Action = "unmount"
		if out := reconcile(q, current, s, syscall.EBUSY); out.Code != "failed" || out.Items[0].Current != q.Path {
			t.Fatal(out)
		}
		if out := reconcile(q, current, s, nil); out.Code != "unknown" {
			t.Fatal(out)
		}
		q.Action = "enable"
		if q.matches(current) || !q.matches(v) {
			t.Fatal(q)
		}
		data := current.content(q.Path)
		if property(data, "Where") != q.Path || property(data, "Type") != typ || property(data, "What") != v.source() {
			t.Fatal(data)
		}
		if current.owned(unitName(q.Path), q.Path, data+"Options=external\n") {
			t.Fatal("edited unit")
		}
		s.items[0].Boot = "external"
		if out := reconcile(q, current, s, os.ErrExist); out.Code != "unknown" || out.Items[0].Boot != "external" {
			t.Fatal(out)
		}
		v.config("UUID=" + v.id + " /srv/data " + typ + " unknown,acl 0 0")
		if v.Boot != "external" || q.matches(v) {
			t.Fatal(v)
		}
		b, e := json.Marshal(v)
		if e != nil || strings.Contains(string(b), "private") {
			t.Fatal(string(b), e)
		}
	}
}

func TestMountDependencies(t *testing.T) {
	const name = "mnt-data.mount"
	const data = "LoadState=not-found\nFragmentPath=\nDropInPaths=\nWantedBy=\nRequiredBy=\nBoundBy=\n"
	v := Volume{Boot: "none"}
	if !v.dependencies(name, name, ".mount", data) {
		t.Fatal("unused target")
	}
	for _, field := range []string{"DropInPaths", "RequiredBy", "BoundBy", "WantedBy", "FragmentPath", "LoadState"} {
		if v.dependencies(name, name, ".mount", strings.Replace(data, field+"=", field+"=external", 1)) {
			t.Fatal(field)
		}
	}
	if v.dependencies(name, name, ".mount", "LoadState=loaded\n") {
		t.Fatal("incomplete dependencies")
	}
	v.Boot = "owned"
	owned := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(data, "not-found", "loaded"), "FragmentPath=", "FragmentPath="+units+name), "WantedBy=", "WantedBy=local-fs.target")
	if !v.dependencies(name, name, ".mount", owned) {
		t.Fatal("owned unit")
	}
}

func TestDirectRootAndNestedTarget(t *testing.T) {
	roots := map[string]string{}
	d := Disk{Name: "sda"}
	for _, name := range []string{"md0p1", "dm-0p1"} {
		if directRoot(roots, d, Node{Name: name, Kind: "partition"}, "9:1", "") {
			t.Fatal(name)
		}
	}
	if !directRoot(roots, d, Node{Name: "sda1", Kind: "partition"}, "8:1", "8:1") || directRoot(roots, Disk{Name: "sdb"}, Node{Name: "sdb1", Kind: "partition"}, "8:1", "8:1") || roots["8:1"] != "sda" {
		t.Fatal(roots)
	}
	path := "/mnt/a-b/c_d"
	if !validTarget(path) || unitName(path) != `mnt-a\x2db-c_d.mount` || !overlaps("/mnt/a-b", path) || !overlaps(path+"/child", path) || overlaps("/mnt/a", path) {
		t.Fatal(path)
	}
	v := Volume{Boot: "owned", Target: path, Device: "sdb", Writable: true}
	q := MountRequest{Action: "disable", Device: "sdb", Path: path}
	if !q.matches(v) || !strings.Contains(v.content(path), "ConditionDirectoryNotEmpty=!"+path) {
		t.Fatal("boot protection")
	}
}

func TestNestedUnitConflict(t *testing.T) {
	target := unitName("/mnt/a-b/data")
	for _, name := range []string{unitName("/mnt/a-b"), unitName("/mnt/a-b/data/sub"), `mnt-a\x2db.automount`} {
		if !relatedUnit(target, name) {
			t.Fatal(name)
		}
	}
	for _, name := range []string{unitName("/mnt/a"), unitName("/mnt/a-b/data-1"), "mnt.service"} {
		if relatedUnit(target, name) {
			t.Fatal(name)
		}
	}
}

func TestMountRejectsReplacementAfterInventory(t *testing.T) {
	f := fixture("sda", "naa.root")
	blockFixture(f, "sdb", "8:16", "42", "")
	blockFixture(f, "sdb/sdb1", "8:17", "", "")
	f["sys/block/sdb/device/wwid"] = file("naa.data")
	f["proc/self/mountinfo"] = file("1 0 8:0 / / rw - ext4 /dev/sda rw\n")
	f["proc/swaps"] = file("Filename Type Size Used Priority\n")
	f["etc/fstab"] = file("")
	for name, dev := range map[string]string{"sda": "8:0", "sdb": "8:16", "sdb1": "8:17"} {
		f["sys/class/block/"+name+"/dev"] = file(dev)
		f["run/udev/data/b"+dev] = file("E:ID_FS_TYPE=ext4\nE:ID_FS_UUID=01234567-1234-1234-1234-123456789abc\n")
	}
	inv, err := scan(t.Context(), f, true)
	if err != nil || inv.Partial {
		t.Fatal(inv, err)
	}
	before, err := inspectInventory(f, inv, false)
	if err != nil || before.partial || len(before.items) != 3 || before.items[2].seq != "42" || before.items[2].Device != "sdb1" {
		t.Fatal(before, err)
	}
	for _, seq := range []string{"43", ""} {
		// 设备名、分区号和缓存 UUID 均未变，仅内核实例发生变化或无法读取。
		f["sys/block/sdb/diskseq"] = file(seq)
		after, err := inspectInventory(f, inv, false)
		if err != nil || !after.partial || len(after.items) != 1 || after.items[0].Device != "sda" || after.items[0].Writable {
			t.Fatal(after, err)
		}
	}
}
