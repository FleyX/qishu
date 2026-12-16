package monitor

import (
	"testing"
	"testing/fstest"
)

func TestSeries(t *testing.T) {
	proc := fstest.MapFS{}
	put := func(name, body string) { proc[name] = &fstest.MapFile{Data: []byte(body)} }
	put("sys/kernel/hostname", "box\n")
	put("sys/kernel/osrelease", "6.test\n")
	put("uptime", "100.42 55")
	put("loadavg", "0 1.2 3 1/1024 999")
	put("meminfo", "MemTotal: 100 kB\nMemAvailable: 40 kB\nCached: 15 kB\nSwapTotal: 20 kB\nSwapFree: 12 kB")
	put("stat", "cpu 10 0 0 90 0 0 0 0 5 0\ncpu0 10 0 0 40 0 0 0 0\ncpu2 0 0 0 50 0 0 0 0")
	s := New("native")
	s.proc = proc
	s.sys = fstest.MapFS{}
	a := s.sample(0)
	if a.Host != "box" || a.Kernel != "6.test" || *a.Uptime != 100 || a.Points[0].CPU != nil || *a.Points[0].Used != 60 || a.Memory.SwapUsed != 8 || a.Memory.Cached != 15 || a.Points[0].Load[1] != 1.2 {
		t.Fatal(a)
	}
	put("stat", "cpu 30 0 5 155 10 0 0 0 20 0\ncpu0 30 0 5 65 0 0 0 0\ncpu2 0 0 0 90 10 0 0 0")
	if len(s.sample(1000).Points) != 1 {
		t.Fatal("duplicate")
	}
	b := s.sample(5000)
	if *b.Points[1].CPU != 25 || *b.Cores[0].Usage != 50 || *b.Cores[1].Usage != 0 {
		t.Fatal(b)
	}
	put("stat", "cpu 0 0 0 0 0 0 0 0\ncpu3 0 0 0 0 0 0 0 0")
	put("loadavg", "NaN 1 2")
	delete(proc, "meminfo")
	c := s.sample(10000)
	if c.Points[2].CPU != nil || c.Cores[0].Usage != nil || c.Memory != nil || c.Points[2].Load != nil || c.Host != "box" {
		t.Fatal(c)
	}
	put("stat", "cpu 10 0 0 90 0 0 0 0")
	d := s.sample(910000)
	if len(d.Points) != 2 || d.Points[1].CPU != nil {
		t.Fatal(d)
	}
	put("stat", "cpu 20 0 0 100 0 0 0 0")
	if *s.sample(915000).Points[1].CPU != 50 {
		t.Fatal("recovery")
	}
}

func TestAlertSamples(t *testing.T) {
	s := New("mock")
	samples := s.AlertSamples()
	s.sample(10000)
	s.sample(10001)
	if len(samples) != 1 {
		t.Fatal("duplicate sample")
	}
	first := <-samples
	if first.Sequence != 1 || first.Point.CPU == nil || first.Interval != 5 {
		t.Fatal(first)
	}
	for i := 1; i <= 33; i++ {
		s.sample(int64(10000 + i*5000))
	}
	for range 32 {
		<-samples
	}
	s.sample(180000)
	if next := <-samples; next.Sequence != 35 {
		t.Fatal(next.Sequence)
	}
}

func TestCachedSensorsNeverSamples(t *testing.T) {
	s := New("mock")
	samples := s.AlertSamples()
	if got := s.CachedSensors(); got == nil || len(got) != 0 || len(samples) != 0 {
		t.Fatalf("cold cache %v, samples %d", got, len(samples))
	}
	s.last.Sensors = []Sensor{{Name: "synthetic", State: "failed"}}
	got := s.CachedSensors()
	if len(got) != 1 || got[0].Name != "synthetic" || len(samples) != 0 || len(s.last.Points) != 0 {
		t.Fatalf("warm cache %v, samples %d", got, len(samples))
	}
}
