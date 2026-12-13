package monitor

import (
	"io/fs"
	"strconv"
	"strings"
)

type Rates [2]float64
type Device struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Capacity *uint64 `json:"capacity,omitempty"`
	Rates    *Rates  `json:"rates,omitempty"`
	Failed   bool    `json:"failed"`
}
type Group struct {
	Devices []Device `json:"devices"`
	Total   *Rates   `json:"total,omitempty"`
	Partial bool     `json:"partial"`
}

func demoGroup(name string, capacity *uint64, seconds float64) Group {
	d := Device{ID: name, Name: name, Capacity: capacity}
	if seconds > 0 {
		d.Rates = &Rates{2048, 1024}
	}
	return Group{Devices: []Device{d}, Total: d.Rates}
}

func (s *Sampler) devices(root string, seconds float64, next map[string][2]uint64) Group {
	entries, err := fs.ReadDir(s.sys, root)
	g := Group{Devices: []Device{}, Partial: err != nil}
	disk := root == "block"
	hasLeaf := false
	for _, entry := range entries {
		name := entry.Name()
		if !disk && name == "lo" || disk && (strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram")) {
			continue
		}
		base := root + "/" + name + "/"
		read := func(path string) string {
			b, err := fs.ReadFile(s.sys, base+path)
			if err != nil {
				return ""
			}
			return strings.TrimSpace(string(b))
		}
		identity := "ifindex"
		if disk {
			identity = "diskseq"
		}
		seq := read(identity)
		d := Device{Name: name, ID: name + ":" + seq}
		var a, b string
		scale := 1.0
		var leaf bool
		if disk {
			// size 和 stat 都由内核维护，单位固定为 512 字节扇区，不访问介质或挂载点。
			scale = 512
			if n, e := strconv.ParseUint(read("size"), 10, 55); e == nil {
				d.Capacity = new(n * 512)
			} else {
				g.Partial = true
			}
			fields := strings.Fields(read("stat"))
			if len(fields) >= 7 {
				a, b = fields[2], fields[6]
			}
			slaves, e := fs.ReadDir(s.sys, base+"slaves")
			leaf = e == nil && len(slaves) == 0
			g.Partial = g.Partial || e != nil
		} else {
			a, b = read("statistics/rx_bytes"), read("statistics/tx_bytes")
			links, e := fs.ReadDir(s.sys, root+"/"+name)
			link := read("iflink")
			leaf = e == nil && link == seq
			for _, l := range links {
				if strings.HasPrefix(l.Name(), "lower_") {
					leaf = false
				}
			}
			g.Partial = g.Partial || e != nil || link == ""
		}
		hasLeaf = hasLeaf || leaf
		x, ex := strconv.ParseUint(a, 10, 64)
		y, ey := strconv.ParseUint(b, 10, 64)
		_, es := strconv.ParseUint(seq, 10, 64)
		// 热插拔可能复用名称，读取前后核对设备身份。
		d.Failed = ex != nil || ey != nil || es != nil || seq != read(identity)
		if !d.Failed {
			key := root + "/" + d.ID
			next[key] = [2]uint64{x, y}
			if old, ok := s.counters[key]; ok && seconds > 0 && x >= old[0] && y >= old[1] {
				d.Rates = &Rates{float64(x-old[0]) * scale / seconds, float64(y-old[1]) * scale / seconds}
				if leaf {
					if g.Total == nil {
						g.Total = &Rates{}
					}
					for i, v := range d.Rates {
						g.Total[i] += v
					}
				}
			}
		}
		g.Partial = g.Partial || d.Failed || (seconds > 0 && leaf && d.Rates == nil)
		g.Devices = append(g.Devices, d)
	}
	if !hasLeaf && len(g.Devices) > 0 {
		g.Partial = true
	}
	return g
}
