package monitor

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

type Sensor struct {
	Name    string   `json:"name"`
	State   string   `json:"state"`
	At      *int64   `json:"at,omitempty"`
	Celsius *float64 `json:"celsius,omitempty"`
	Alarm   bool     `json:"alarm,omitempty"`
}

func (s *Sampler) sensors(now int64, disks Group) []Sensor {
	out := []Sensor{}
	read := func(path string) (string, error) {
		b, err := fs.ReadFile(s.sys, path)
		return strings.TrimSpace(string(b)), err
	}
	for _, d := range disks.Devices {
		// runtime active 不能证明盘片在转。只读取内核电源状态，绝不向磁盘发送温度请求。
		base := "block/" + d.Name + "/"
		v := Sensor{Name: d.Name, State: "unknown"}
		status, err := read(base + "device/power/runtime_status")
		seq, e := read(base + "diskseq")
		switch {
		case e != nil || d.ID != d.Name+":"+seq || err != nil && !errors.Is(err, fs.ErrNotExist):
			v.State = "failed"
		case status == "suspended":
			v.State = "sleeping"
			v.At = &now
		}
		out = append(out, v)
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
