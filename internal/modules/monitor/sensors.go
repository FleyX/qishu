package monitor

import (
	"errors"
	"io/fs"
	"os"
	"qishu/internal/modules/disks"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Sensor struct {
	instance string
	Health   *disks.Health `json:"health,omitempty"`
	Name     string        `json:"name"`
	State    string        `json:"state"`
	At       *int64        `json:"at,omitempty"`
	Celsius  *float64      `json:"celsius,omitempty"`
	Alarm    bool          `json:"alarm,omitempty"`
}

func (s *Sampler) diskSensor(name, id string, now int64) Sensor {
	h := s.health(name, strings.TrimPrefix(id, name+":"), now)
	v := Sensor{instance: id, Name: name, State: "unknown", Health: h}
	switch h.Power {
	case "failed":
		v.State = "failed"
	case "suspended":
		v.State = "sleeping"
		v.At = &now
	}
	return v
}

func (s *Sampler) sensors(now int64, group Group) []Sensor {
	out := []Sensor{}
	for _, d := range group.Devices {
		out = append(out, s.diskSensor(d.Name, d.ID, now))
	}
	entries, err := fs.ReadDir(s.sys, "class/hwmon")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		out = append(out, Sensor{Name: "hwmon", State: "failed"})
	}
	for _, entry := range entries {
		if v, ok := s.cpuSensor(entry.Name(), now); ok {
			out = append(out, v)
		}
	}
	return out
}

type systemFS struct{ fs.FS }

func (s *Sampler) cpuSensor(name string, now int64) (Sensor, bool) {
	v := Sensor{Name: name, State: "failed"}
	base := "class/hwmon/" + name
	var dir fs.FS
	if _, native := s.sys.(systemFS); native {
		// 固定目录句柄，避免热插拔复用 hwmon 编号后误读磁盘传感器。
		root, err := os.OpenRoot("/sys/" + base)
		if err != nil {
			return v, true
		}
		defer root.Close()
		dir = root.FS()
	} else {
		var err error
		dir, err = fs.Sub(s.sys, base)
		if err != nil {
			return v, true
		}
	}
	driver, err := fs.ReadFile(dir, "name")
	if err != nil {
		return v, true
	}
	id := strings.TrimSpace(string(driver))
	if id != "coretemp" && id != "k10temp" {
		return Sensor{}, false
	}
	v.Name = id + " · " + name
	read := func(path string) (int64, error) {
		raw, err := fs.ReadFile(dir, path)
		if err != nil {
			return 0, err
		}
		return strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 32)
	}
	n, err := read("temp1_input")
	if err != nil || n < -273150 || n > 300000 {
		return v, true
	}
	v.State = "ok"
	v.Celsius = new(float64(n) / 1000)
	v.At = &now
	threshold, err := read("temp1_crit")
	v.Alarm = err == nil && threshold > 0 && n >= threshold
	return v, true
}

func (s *Sampler) health(name, seq string, now int64) *disks.Health {
	h := &disks.Health{PowerAt: now, Power: disks.Power(s.sys, name, seq)}
	if r, ok := s.readings[name+":"+seq]; ok && h.Power != "failed" {
		h.Last = &r
	}
	return h
}
func (s *Sampler) DiskHealth(v *disks.Inventory) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range v.Items {
		d := &v.Items[i]
		if v.Mode == "native" && d.State != "changed" {
			d.Health = s.health(d.Name, d.Sequence, time.Now().UnixMilli())
		}
	}
}
func (s *Sampler) Remember(name, seq string, r disks.Reading) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readings == nil {
		s.readings = map[string]disks.Reading{}
	}
	for key := range s.readings {
		if strings.HasPrefix(key, name+":") && key != name+":"+seq {
			delete(s.readings, key)
		}
	}
	id := name + ":" + seq
	if prev, ok := s.readings[id]; ok && prev.At > r.At {
		return
	}
	s.readings[id] = r
	// 合并窗口内也发布新结果，避免改动告警队列中已发出的快照。
	for i, v := range s.last.Sensors {
		if v.instance == id {
			s.last.Sensors = slices.Clone(s.last.Sensors)
			s.last.Sensors[i] = s.diskSensor(name, id, time.Now().UnixMilli())
			break
		}
	}
}

// CachedSensors 供概览隐藏实时趋势时读取。只使用已有快照，不改变空闲采样节奏。
func (s *Sampler) CachedSensors() []Sensor {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Sensor{}, s.last.Sensors...)
}
