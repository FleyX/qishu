package monitor

import (
	"context"
	"database/sql"
	"io/fs"
	"math"
	"os"
	"qishu/internal/modules/disks"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Core struct {
	Name  string   `json:"name"`
	Usage *float64 `json:"usage,omitempty"`
}
type Memory struct {
	Total     uint64 `json:"total"`
	Available uint64 `json:"available"`
	Cached    uint64 `json:"cached"`
	SwapTotal uint64 `json:"swapTotal"`
	SwapUsed  uint64 `json:"swapUsed"`
}
type Point struct {
	Network Group     `json:"network"`
	Disks   Group     `json:"disks"`
	At      int64     `json:"at"`
	CPU     *float64  `json:"cpu,omitempty"`
	Used    *float64  `json:"used,omitempty"`
	Load    []float64 `json:"load,omitempty"`
}
type Snapshot struct {
	HistoryFailed bool     `json:"historyFailed"`
	Policy        Policy   `json:"policy"`
	Sensors       []Sensor `json:"sensors"`
	Mode          string   `json:"mode"`
	Host          string   `json:"host,omitempty"`
	Kernel        string   `json:"kernel,omitempty"`
	Uptime        *int64   `json:"uptime,omitempty"`
	Memory        *Memory  `json:"memory,omitempty"`
	Cores         []Core   `json:"cores"`
	Points        []Point  `json:"points"`
}
type ticks [8]uint64
type Sample struct {
	Point                               Point
	Sensors                             []Sensor
	Interval, Sequence                  int64
	CPUFailed, MemoryFailed, LoadFailed bool
}

// 只订阅实际采样，慢投递不得阻塞监控。序号用于识别队列溢出。
func (s *Sampler) AlertSamples() <-chan Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.samples == nil {
		s.samples = make(chan Sample, 32)
	}
	return s.samples
}

type Sampler struct {
	readings map[string]disks.Reading
	samples  chan Sample
	sequence int64
	db       *sql.DB
	flushMu  sync.Mutex
	pending  []Point
	failed   bool
	policy   Policy
	changed  chan struct{}
	mu       sync.Mutex
	proc     fs.FS
	sys      fs.FS
	counters map[string][2]uint64
	mode     string
	previous map[string]ticks
	last     Snapshot
}

func New(mode string) *Sampler {
	return &Sampler{policy: DefaultPolicy(), changed: make(chan struct{}, 1), mode: mode, proc: os.DirFS("/proc"), sys: systemFS{os.DirFS("/sys")}}
}

func (s *Sampler) Read(ctx context.Context) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	v := s.sample(time.Now().UnixMilli())
	v.HistoryFailed = s.failed
	return v, nil
}

func (s *Sampler) sample(now int64) Snapshot {
	return s.collect(now, s.policy.Active)
}

func (s *Sampler) collect(now, interval int64) Snapshot {
	history := s.last.Points
	var seconds float64
	if n := len(history); n > 0 {
		delta := now - history[n-1].At
		// 合并多窗口请求。长时间无人查看后重新建立基线，避免跨缺口计算平均值。
		if delta >= 0 && delta < s.policy.Active*1000 {
			return s.last
		}
		if delta < 0 {
			history = nil
		}
		if delta < 0 || delta > interval*2000 {
			s.previous = nil
		} else {
			seconds = float64(delta) / 1000
		}
		for len(history) > 0 && history[0].At < now-900000 {
			history = history[1:]
		}
	}
	v := Snapshot{Policy: s.policy, Sensors: []Sensor{}, Mode: s.mode, Cores: []Core{}}
	p := Point{At: now}
	switch s.mode {
	case "native":
		baseline := map[string][2]uint64{}
		p.Network = s.devices("class/net", seconds, baseline)
		p.Disks = s.devices("block", seconds, baseline)
		s.counters = baseline
		v.Sensors = s.sensors(now, p.Disks)
		read := func(name string) string {
			b, err := fs.ReadFile(s.proc, name)
			if err != nil {
				return ""
			}
			return strings.TrimSpace(string(b))
		}
		v.Host = read("sys/kernel/hostname")
		v.Kernel = read("sys/kernel/osrelease")
		if u := numbers(read("uptime"), 1); u != nil && u[0] < math.MaxInt64 {
			v.Uptime = new(int64(u[0]))
		}
		p.Load = numbers(read("loadavg"), 3)
		v.Memory = memory(read("meminfo"))
		next := map[string]ticks{}
		for line := range strings.Lines(read("stat")) {
			fields := strings.Fields(line)
			if len(fields) < 9 || !strings.HasPrefix(fields[0], "cpu") {
				continue
			}
			name := fields[0]
			if name != "cpu" {
				if _, err := strconv.ParseUint(name[3:], 10, 32); err != nil {
					continue
				}
			}
			usage := s.measure(name, fields[1:9], next)
			if name == "cpu" {
				p.CPU = usage
			} else {
				v.Cores = append(v.Cores, Core{name, usage})
			}
		}
		s.previous = next
	case "mock":
		v.Sensors = []Sensor{{Name: "CPU", State: "ok", Celsius: new(42.0), At: &now}, {Name: "sda", State: "sleeping", At: &now}}
		p.Network = demoGroup("eth0", nil, seconds)
		p.Disks = demoGroup("sda", new(uint64(1<<40)), seconds)
		v.Host, v.Kernel, v.Uptime = "demo", "Linux demo", new(now/1000%86400)
		v.Memory = &Memory{8388608, 5242880, 1048576, 0, 0}
		p.Load = []float64{0.5, 0.4, 0.3}
		a := float64(now / 5000 % 50)
		v.Cores = []Core{{"cpu0", &a}, {"cpu1", new(20.0)}}
		p.CPU = new((a + 20) / 2)
	}
	if m := v.Memory; m != nil {
		p.Used = new(100 * float64(m.Total-m.Available) / float64(m.Total))
	}
	v.Points = append(history, p)
	if s.db != nil && !s.policy.Disabled {
		if len(s.pending) >= 180 {
			s.failed = true
			s.pending = s.pending[1:]
		}
		s.pending = append(s.pending, p)
	}
	s.sequence++
	sample := Sample{Point: p, Sensors: v.Sensors, Interval: interval, Sequence: s.sequence}
	if s.mode == "native" {
		_, present := s.previous["cpu"]
		sample.CPUFailed = !present || seconds > 0 && p.CPU == nil
		sample.MemoryFailed = v.Memory == nil
		sample.LoadFailed = len(p.Load) == 0
	}
	select {
	case s.samples <- sample:
	default:
	}
	s.last = v
	return v
}

func numbers(raw string, n int) []float64 {
	f := strings.Fields(raw)
	if len(f) < n {
		return nil
	}
	out := make([]float64, n)
	for i := range out {
		x, err := strconv.ParseFloat(f[i], 64)
		if err != nil || x < 0 || math.IsNaN(x) || math.IsInf(x, 0) {
			return nil
		}
		out[i] = x
	}
	return out
}

func memory(raw string) *Memory {
	values := map[string]uint64{}
	for line := range strings.Lines(raw) {
		f := strings.Fields(line)
		if len(f) != 3 || f[2] != "kB" {
			continue
		}
		if x, err := strconv.ParseUint(f[1], 10, 64); err == nil {
			values[f[0]] = x
		}
	}
	for _, k := range []string{"MemTotal:", "MemAvailable:", "Cached:", "SwapTotal:", "SwapFree:"} {
		if _, ok := values[k]; !ok {
			return nil
		}
	}
	total, available, swap, free := values["MemTotal:"], values["MemAvailable:"], values["SwapTotal:"], values["SwapFree:"]
	if total == 0 || available > total || free > swap {
		return nil
	}
	return &Memory{total, available, values["Cached:"], swap, swap - free}
}

func (s *Sampler) measure(name string, fields []string, next map[string]ticks) *float64 {
	// guest 已包含在 user 和 nice 中，idle 和 iowait 不计入忙碌时间。
	var cur ticks
	for i, f := range fields {
		n, err := strconv.ParseUint(f, 10, 64)
		if err != nil {
			return nil
		}
		cur[i] = n
	}
	next[name] = cur
	prev, ok := s.previous[name]
	if !ok {
		return nil
	}
	var total, busy float64
	for i, n := range cur {
		if n < prev[i] {
			return nil
		}
		d := float64(n - prev[i])
		total += d
		if i != 3 && i != 4 {
			busy += d
		}
	}
	if total == 0 {
		return nil
	}
	return new(100 * busy / total)
}
