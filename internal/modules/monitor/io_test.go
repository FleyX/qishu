package monitor

import (
	"io/fs"
	"testing"
	"testing/fstest"
)

func TestDeviceSeries(t *testing.T) {
	sys := fstest.MapFS{}
	put := func(path, body string) { sys[path] = &fstest.MapFile{Data: []byte(body)} }
	for _, name := range []string{"eth0", "bond0", "vlan1"} {
		base := "class/net/" + name + "/"
		put(base+"ifindex", "2")
		put(base+"iflink", "2")
		put(base+"statistics/rx_bytes", "100")
		put(base+"statistics/tx_bytes", "20")
	}
	put("class/net/bond0/lower_eth0", "")
	put("class/net/vlan1/iflink", "3")
	for _, name := range []string{"sda", "dm-0"} {
		base := "block/" + name + "/"
		put(base+"diskseq", "9")
		put(base+"size", "2048")
		put(base+"stat", "0 0 10 0 0 0 20 0 0 0 0")
		sys[base+"slaves"] = &fstest.MapFile{Mode: fs.ModeDir}
	}
	put("block/dm-0/slaves/sda", "")
	s := Sampler{policy: DefaultPolicy(), mode: "native", sys: sys, proc: fstest.MapFS{}}
	sample := func(at int64) Point {
		p := s.sample(at).Points
		return p[len(p)-1]
	}
	first := sample(0)
	if first.Network.Total != nil || first.Disks.Total != nil || *first.Disks.Devices[1].Capacity != 1048576 {
		t.Fatal(first)
	}
	for _, name := range []string{"eth0", "bond0", "vlan1"} {
		put("class/net/"+name+"/statistics/rx_bytes", "700")
		put("class/net/"+name+"/statistics/tx_bytes", "80")
	}
	for _, name := range []string{"sda", "dm-0"} {
		put("block/"+name+"/stat", "0 0 22 0 0 0 56 0 0 0 0")
	}
	p := sample(6000)
	if *p.Network.Total != (Rates{100, 10}) || *p.Disks.Total != (Rates{1024, 3072}) || *p.Disks.Devices[0].Rates != *p.Disks.Total || p.Network.Partial || p.Disks.Partial {
		t.Fatal(p)
	}
	put("class/net/eth0/statistics/rx_bytes", "1")
	put("block/dm-0/stat", "broken")
	put("block/sda/stat", "0 0 32 0 0 0 56")
	p = sample(11000)
	if p.Network.Total != nil || !p.Disks.Partial || !p.Disks.Devices[0].Failed || *p.Disks.Total != (Rates{1024, 0}) {
		t.Fatal(p)
	}
	put("block/sda/diskseq", "10")
	put("block/sda/stat", "0 0 99999999 0 0 0 56")
	p = sample(16000)
	if p.Disks.Total != nil || *p.Network.Total != (Rates{}) {
		t.Fatal(p)
	}
	delete(sys, "block/sda/stat")
	if !sample(21000).Disks.Devices[1].Failed {
		t.Fatal("missing")
	}
	put("block/sda/stat", "0 0 999999999 0 0 0 56")
	if sample(26000).Disks.Total != nil || sample(40000).Network.Total != nil {
		t.Fatal("gap")
	}
	s.sys = fstest.MapFS{}
	if len(sample(45000).Network.Devices) != 0 {
		t.Fatal("removed")
	}
	s.sys = sys
	if sample(50000).Network.Total != nil {
		t.Fatal("returned")
	}
}
