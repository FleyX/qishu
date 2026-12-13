package disks

import (
	"encoding/json"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func file(v string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(v)} }
func blockFixture(f fstest.MapFS, name, dev, seq, holder string) {
	base := "sys/block/" + name + "/"
	f[base+"dev"] = file(dev)
	f[base+"holders"] = &fstest.MapFile{Mode: fs.ModeDir}
	if holder != "" {
		f[base+"holders/"+holder] = file("")
	}
	if seq == "" {
		f[base+"partition"] = file("1")
		return
	}
	f[base+"diskseq"] = file(seq)
	f[base+"size"] = file("2048")
	f[base+"device/state"] = file("running")
}
func fixture(name, id string) fstest.MapFS {
	f := fstest.MapFS{
		"sys/block/" + name + "/device/wwid":  file(id),
		"sys/block/" + name + "/device/model": file("Demo"),
		"proc/self/mountinfo":                 file("41 1 8:0 / /private/secret rw - ext4 /dev/sda rw\n42 1 253:1 / /hidden rw - xfs /dev/mapper/private rw\n"),
	}
	blockFixture(f, name, "8:0", "10", "")
	return f
}

type probe struct {
	fs.FS
	paths []string
}

func (p *probe) Open(name string) (fs.File, error) {
	p.paths = append(p.paths, name)
	return p.FS.Open(name)
}

func TestTopology(t *testing.T) {
	f := fixture("sda", "naa.synthetic")
	blockFixture(f, "sda/sda1", "8:1", "", "md0")
	blockFixture(f, "sdb", "8:16", "11", "md0")
	blockFixture(f, "md0", "9:0", "12", "dm-1")
	blockFixture(f, "dm-1", "253:1", "13", "")
	blockFixture(f, "loop0", "7:0", "14", "")
	p := &probe{FS: f}
	got, err := scan(t.Context(), p, false)
	if err != nil || got.Partial || len(got.Items) != 2 {
		t.Fatal(err, got)
	}
	a, b := got.Items[0], got.Items[1]
	if *a.Capacity != 1<<20 || a.Model != "Demo" || a.State != "online" || len(a.Nodes) != 4 || len(b.Nodes) != 3 {
		t.Fatal(a, b)
	}
	if !reflect.DeepEqual(a.Nodes, []Node{
		{"sda", "disk", []string{"sda1"}, &[]int{41}},
		{"sda1", "partition", []string{"md0"}, &[]int{}},
		{"md0", "logical", []string{"dm-1"}, &[]int{}},
		{"dm-1", "logical", []string{}, &[]int{42}},
	}) {
		t.Fatal(a.Nodes)
	}
	for _, path := range p.paths {
		if path == "proc/self/mountinfo" || path == "sys/block" {
			continue
		}
		if !strings.HasPrefix(path, "sys/block/") {
			t.Fatal(path)
		}
		parts := strings.Split(path, "/")
		switch parts[len(parts)-1] {
		case "sda", "sdb", "md0", "dm-1", "dev", "diskseq", "model", "state", "size", "partition", "holders":
		default:
			t.Fatal("unexpected probe", path)
		}
	}
	raw, _ := json.Marshal(got)
	for _, secret := range []string{"fingerprint", "identity", "synthetic", "hidden", "private"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal(secret)
		}
	}
	delete(f, "sys/block/md0/holders/dm-1")
	delete(f, "sys/block/md0/holders")
	f["proc/self/mountinfo"].Data = append(f["proc/self/mountinfo"].Data, []byte("bad")...)
	got, err = scan(t.Context(), f, true)
	if err != nil || !got.Partial || len(got.Items[0].Nodes) != 3 || got.Items[0].Nodes[1].Mounts != nil || (*got.Items[0].Nodes[0].Mounts)[0] != 41 {
		t.Fatal(err, got)
	}
}

func TestIdentity(t *testing.T) {
	readDisk := func(f fstest.MapFS) Disk {
		t.Helper()
		v, err := scan(t.Context(), f, true)
		if err != nil || len(v.Items) == 0 {
			t.Fatal(v, err)
		}
		raw, _ := json.Marshal(v)
		if strings.Contains(string(raw), "naa.") || strings.Contains(string(raw), "private") {
			t.Fatal("sensitive output")
		}
		return v.Items[0]
	}
	f := fixture("sda", "naa.first")
	a := readDisk(f)
	if a.Identity != "known" || a.Fingerprint == "" || readDisk(fixture("sdb", "naa.first")).Fingerprint != a.Fingerprint || readDisk(fixture("sda", "naa.second")).Fingerprint == a.Fingerprint {
		t.Fatal(a)
	}
	blockFixture(f, "sdb", "8:16", "20", "")
	f["sys/block/sdb/device/wwid"] = file("naa.first")
	if d := readDisk(f); d.Identity != "conflict" || d.Fingerprint != "" {
		t.Fatal(d)
	}
	delete(f, "sys/block/sda/device/wwid")
	f["sys/block/sda/device/state"] = file("offline")
	if d := readDisk(f); d.Identity != "missing" || d.State != "offline" {
		t.Fatal(d)
	}
}

type swapped struct{ fstest.MapFS }

func (s swapped) Open(name string) (fs.File, error) {
	if name == "proc/self/mountinfo" {
		s.MapFS["sys/block/sda/diskseq"] = file("99")
	}
	return s.MapFS.Open(name)
}

func TestChangesAndFailures(t *testing.T) {
	f := fixture("sda", "naa.first")
	v, err := scan(t.Context(), swapped{f}, true)
	if err != nil || !v.Partial || v.Items[0].State != "changed" || v.Items[0].Fingerprint != "" || len(v.Items[0].Nodes) != 0 {
		t.Fatal(v, err)
	}
	delete(f, "proc/self/mountinfo")
	v, err = scan(t.Context(), f, false)
	if err != nil || !v.Partial || v.Items[0].Nodes[0].Mounts != nil {
		t.Fatal(v, err)
	}
	f = fstest.MapFS{"sys/block": {Mode: fs.ModeDir}, "proc/self/mountinfo": file("1 0 0:1 / / rw - tmpfs tmpfs rw")}
	v, err = scan(t.Context(), f, false)
	if err != nil || v.Partial || len(v.Items) != 0 {
		t.Fatal(v, err)
	}
	delete(f, "sys/block")
	if _, err = scan(t.Context(), f, false); err == nil {
		t.Fatal("read failure hidden")
	}
}

func TestAdminCachedAttributesOnly(t *testing.T) {
	for _, tc := range []struct{ name, model, id string }{
		{"sda", "device/model", "device/wwid"},
		{"nvme0n1", "device/model", "wwid"},
		{"mmcblk0", "device/name", "device/cid"},
		{"vda", "device/model", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fixture(tc.name, "naa.synthetic")
			base := "sys/block/" + tc.name
			if tc.id != "" {
				f[base+"/"+tc.id] = file("synthetic")
			}
			p := &probe{FS: f}
			got, err := scan(t.Context(), p, true)
			if err != nil || got.Partial || len(got.Items) != 1 || (got.Items[0].Fingerprint != "") != (tc.id != "") {
				t.Fatal(got, err)
			}
			for _, path := range p.paths {
				switch path {
				case "sys/block", base, "proc/self/mountinfo", base + "/dev", base + "/diskseq", base + "/size", base + "/holders", base + "/device/state", base + "/" + tc.model:
				default:
					if tc.id == "" || path != base+"/"+tc.id {
						t.Fatal("unexpected admin probe", path)
					}
				}
			}
		})
	}
}
