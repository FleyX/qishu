package monitor

import (
	"context"
	"io/fs"
	"qishu/internal/modules/disks"
	"strings"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"
)

func TestIdleAndViewing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New("mock")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go s.Run(ctx)
		synctest.Wait()
		check := func(n int) {
			t.Helper()
			synctest.Wait()
			s.mu.Lock()
			defer s.mu.Unlock()
			if len(s.last.Points) != n {
				t.Fatalf("samples %d want %d", len(s.last.Points), n)
			}
		}
		check(1)
		time.Sleep(59 * time.Second)
		check(1)
		time.Sleep(time.Second)
		check(2)
		s.Configure(Policy{Active: 10, Idle: 120, Days: 365})
		time.Sleep(9 * time.Second)
		s.Read(ctx)
		check(2)
		time.Sleep(time.Second)
		s.Read(ctx)
		check(3)
		time.Sleep(119 * time.Second)
		check(3)
		time.Sleep(time.Second)
		check(4)
		cancel()
		time.Sleep(2 * time.Minute)
		check(4)
	})
}

type guardedFS struct {
	fs.FS
	t *testing.T
}

func (g guardedFS) Open(path string) (fs.File, error) {
	if strings.HasPrefix(path, "class/hwmon/hwmon0/") && !strings.HasSuffix(path, "/name") || strings.HasPrefix(path, "block/sda/device/") && !strings.HasSuffix(path, "/power/runtime_status") {
		g.t.Fatalf("unsafe read %s", path)
	}
	return g.FS.Open(path)
}

func TestSleepingAndLocalFailures(t *testing.T) {
	sys := fstest.MapFS{}
	put := func(path, value string) { sys[path] = &fstest.MapFile{Data: []byte(value)} }
	put("block/sda/diskseq", "1")
	put("block/sda/device/power/runtime_status", "suspended")
	put("block/sda/stat", "0 0 0 0 0 0 0")
	put("block/sda/size", "20")
	put("class/hwmon/hwmon0/name", "drivetemp")
	put("class/hwmon/hwmon1/name", "coretemp")
	put("class/hwmon/hwmon1/temp1_input", "0")
	put("class/hwmon/hwmon2/name", "k10temp")
	put("class/hwmon/hwmon2/temp1_input", "invalid")
	s := New("native")
	s.sys = guardedFS{sys, t}
	s.proc = fstest.MapFS{"loadavg": {Data: []byte("0 0 0")}}
	a := s.sample(1000)
	v := a.Sensors
	if len(v) != 3 || v[0].State != "sleeping" || *v[0].At != 1000 || v[0].Celsius != nil || *v[1].Celsius != 0 || v[2].State != "failed" || len(a.Points[0].Load) != 3 {
		t.Fatal(v)
	}
	put("block/sda/device/power/runtime_status", "active")
	put("class/hwmon/hwmon2/temp1_input", "90000")
	put("class/hwmon/hwmon2/temp1_crit", "90000")
	v = s.sample(6000).Sensors
	if v[0].State != "unknown" || v[0].At != nil || !v[2].Alarm || *v[2].Celsius != 90 {
		t.Fatal(v)
	}
}

func TestHistoricalSMART(t *testing.T) {
	f := fstest.MapFS{"block/sda/diskseq": {Data: []byte("1")}, "block/sda/device/power/runtime_status": {Data: []byte("suspended")}}
	s := New("native")
	s.sys = guardedFS{f, t}
	s.Remember("sda", "1", disks.Reading{State: "bad", Celsius: new(0), At: 123})
	v := disks.Inventory{Mode: "native", Items: []disks.Disk{{Name: "sda", Sequence: "1"}}}
	for range 3 {
		s.DiskHealth(&v)
		h := v.Items[0].Health
		a := s.sensors(1000, Group{Devices: []Device{{Name: "sda", ID: "sda:1"}}})[0]
		if h.Power != "suspended" || a.Health.Power != h.Power || *a.Health.Last != *h.Last || a.Celsius != nil || *h.Last.Celsius != 0 || h.Last.At != 123 {
			t.Fatal(h, a)
		}
	}
	f["block/sda/diskseq"].Data = []byte("2")
	s.DiskHealth(&v)
	if v.Items[0].Health.Last != nil || v.Items[0].Health.Power != "failed" {
		t.Fatal(v)
	}
	v.Items[0].Sequence = "2"
	s.DiskHealth(&v)
	if v.Items[0].Health.Last != nil {
		t.Fatal(v)
	}
}

func TestRememberRebuildsPowerState(t *testing.T) {
	f := fstest.MapFS{"block/sda/diskseq": {Data: []byte("1")}, "block/sda/device/power/runtime_status": {Data: []byte("suspended")}}
	s := New("native")
	s.sys = guardedFS{f, t}
	before := []Sensor{s.diskSensor("sda", "sda:1", 100)}
	s.last.Sensors = before
	v := disks.Inventory{Mode: "native", Items: []disks.Disk{{Name: "sda", Sequence: "1"}}}
	for i, power := range []string{"active", "suspended", "active"} {
		f["block/sda/device/power/runtime_status"].Data = []byte(power)
		s.Remember("sda", "1", disks.Reading{At: int64(i + 1), State: "good"})
		s.DiskHealth(&v)
		a := s.last.Sensors[0]
		h := v.Items[0].Health
		if a.Health.Power != power || h.Power != power || a.Health.Last.At != h.Last.At || a.Health.Last.At != int64(i+1) {
			t.Fatal(a, h)
		}
		if power == "active" && (a.At != nil || a.State != "unknown") || power == "suspended" && (a.At == nil || a.State != "sleeping" || *a.At != a.Health.PowerAt) {
			t.Fatal(a)
		}
		if before[0].State != "sleeping" || *before[0].At != 100 || before[0].Health.Last != nil {
			t.Fatal("mutated published sample")
		}
	}
}
