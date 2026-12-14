package tasks

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

const systemd = "org.freedesktop.systemd1"
const manager = systemd + ".Manager."

type unit struct {
	Name, Description, Load, Active, Sub, Following string
	Path                                            dbus.ObjectPath
	Job                                             uint32
	JobType                                         string
	JobPath                                         dbus.ObjectPath
}
type file struct{ Path, State string }
type properties map[string]dbus.Variant

func native(ctx context.Context) (Inventory, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return readBus(ctx, "unix:path=/run/dbus/system_bus_socket")
}

func readBus(ctx context.Context, address string) (Inventory, error) {
	return inventoryBus(ctx, address, nil)
}

// IdentityTimers 同时覆盖停用和外部定时器，只取实际服务运行身份。
func IdentityTimers(ctx context.Context, name, uid string) ([]string, error) {
	return identityTimers(ctx, name, uid, false)
}
func GroupTimers(ctx context.Context, name, gid string) ([]string, error) {
	return identityTimers(ctx, name, gid, true)
}
func identityTimers(ctx context.Context, name, uid string, group bool) ([]string, error) {
	var timers []string
	_, err := inventoryBus(ctx, "unix:path=/run/dbus/system_bus_socket", func(timer, user string, groups []string) {
		if (!group && (user == name || user == uid)) || (group && (slices.Contains(groups, name) || slices.Contains(groups, uid))) {
			timers = append(timers, timer)
		}
	})
	slices.Sort(timers)
	return timers, err
}
func inventoryBus(ctx context.Context, address string, identity func(string, string, []string)) (Inventory, error) {
	conn, err := dbus.Connect(address, dbus.WithContext(ctx))
	if err != nil {
		return Inventory{}, err
	}
	defer conn.Close()
	m := conn.Object(systemd, "/org/freedesktop/systemd1")
	var units []unit
	var files []file
	list := func(method string, dst any) error {
		return m.CallWithContext(ctx, manager+method, 0, []string{}, []string{"*.timer"}).Store(dst)
	}
	e1 := list("ListUnitsByPatterns", &units)
	e2 := list("ListUnitFilesByPatterns", &files)
	if e1 != nil && e2 != nil {
		return Inventory{}, errors.New("timer inventory unavailable")
	}
	rows := merge(units, files)
	partial := e1 != nil || e2 != nil
	for i := range rows {
		t := &rows[i]
		if ctx.Err() != nil {
			partial = true
			break
		}
		if strings.HasSuffix(t.Name, "@.timer") {
			t.Active = "na"
			t.NextState = "na"
			t.Schedule = "na"
			continue
		}
		var obj dbus.ObjectPath
		// 只加载元数据，不启动单元。已停用的文件也需要查询生效规则。
		if m.CallWithContext(ctx, manager+"LoadUnit", 0, t.Name).Store(&obj) != nil {
			partial = true
			continue
		}
		get := func(kind string) properties {
			call := conn.Object(systemd, obj).CallWithContext(ctx, "org.freedesktop.DBus.Properties.GetAll", 0, systemd+"."+kind)
			if call.Err != nil || len(call.Body) != 1 {
				partial = true
				return nil
			}
			p, ok := call.Body[0].(map[string]dbus.Variant)
			if !ok {
				partial = true
				return nil
			}
			return p
		}
		u := get("Unit")
		timer := get("Timer")
		if identity != nil {
			reload, known := u["NeedDaemonReload"].Value().(bool)
			target := value[string](timer, "Unit")
			if value[string](u, "LoadState") != "loaded" || target == "" || !known || reload {
				partial = true
				continue
			}
			if !strings.HasSuffix(target, ".service") {
				partial = true
				continue
			}
			if m.CallWithContext(ctx, manager+"LoadUnit", 0, target).Store(&obj) != nil {
				partial = true
				continue
			}
			service := get("Unit")
			reload, known = service["NeedDaemonReload"].Value().(bool)
			props := get("Service")
			user, ok := props["User"].Value().(string)
			group, hasGroup := props["Group"].Value().(string)
			extra, hasExtra := props["SupplementaryGroups"].Value().([]string)
			if !ok || !hasGroup || !hasExtra || value[string](service, "LoadState") != "loaded" || !known || reload {
				partial = true
				continue
			}
			identity(t.Name, user, append(extra, group))
			continue
		}
		apply(t, u, timer)
	}
	if identity != nil && partial {
		return Inventory{}, errors.New("timer references unavailable")
	}
	return snapshot("native", rows, partial, time.Now().UnixMilli()), nil
}

func merge(units []unit, files []file) []Task {
	rows := make([]Task, 0, len(units)+len(files))
	index := map[string]int{}
	add := func(name string) *Task {
		if i, ok := index[name]; ok {
			return &rows[i]
		}
		index[name] = len(rows)
		rows = append(rows, Task{Name: name, Owner: "unknown", Active: "readFailed", Boot: "readFailed", Rules: []string{}, Schedule: "failed", NextState: "failed"})
		return &rows[len(rows)-1]
	}
	for _, f := range files {
		if f.State == "alias" {
			continue
		}
		t := add(path.Base(f.Path))
		t.Boot = boot(f.State)
		if !strings.HasPrefix(t.Name, "qishu-") {
			t.Owner = "external"
		}
	}
	for _, u := range units {
		if u.Following != "" {
			continue
		}
		t := add(u.Name)
		if u.Active != "" {
			t.Active = u.Active
		}
		if u.Load == "loaded" && !strings.HasPrefix(u.Name, "qishu-") {
			t.Owner = "external"
		}
	}
	return rows
}

func boot(state string) string {
	switch state {
	case "enabled", "disabled", "enabled-runtime", "masked", "masked-runtime":
		return state
	case "static", "transient", "generated", "indirect", "linked", "linked-runtime":
		return "na"
	case "bad":
		return "readFailed"
	}
	return "unknown"
}

func value[T any](p properties, k string) T { v, _ := p[k].Value().(T); return v }

func apply(t *Task, u, p properties) {
	if a := value[string](u, "ActiveState"); a != "" {
		t.Active = a
	}
	if b := value[string](u, "UnitFileState"); b != "" {
		t.Boot = boot(b)
	}
	if value[bool](u, "Transient") {
		t.Boot = "na"
	}
	if value[string](u, "LoadState") == "masked" {
		t.Schedule = "na"
		t.NextState = "na"
		return
	}
	if value[string](u, "LoadState") != "loaded" && u != nil {
		return
	}
	if strings.HasPrefix(t.Name, "qishu-") && managed(t.Name, u, p, marked) {
		t.Owner = "managed"
		t.Source = importOrigin(t.Name)
	}
	if t.Active == "inactive" || t.Active == "failed" {
		t.NextState = "na"
	}
	if p == nil {
		return
	}
	var calendar []struct {
		Kind, Expression string
		Next             uint64
	}
	var relative []struct {
		Kind           string
		Interval, Next uint64
	}
	c := p["TimersCalendar"].Value() != nil && p["TimersCalendar"].Store(&calendar) == nil
	r := p["TimersMonotonic"].Value() != nil && p["TimersMonotonic"].Store(&relative) == nil
	for _, rule := range calendar {
		t.Rules = append(t.Rules, rule.Kind+"="+rule.Expression)
	}
	for _, rule := range relative {
		key := strings.TrimSuffix(rule.Kind, "USec") + "Sec"
		interval := fmt.Sprintf("%dus", rule.Interval)
		if rule.Interval <= math.MaxInt64/1000 {
			interval = (time.Duration(rule.Interval) * time.Microsecond).String()
		}
		t.Rules = append(t.Rules, key+"="+interval)
	}
	for _, key := range []string{"OnClockChange", "OnTimezoneChange"} {
		if value[bool](p, key) {
			t.Rules = append(t.Rules, key+"=yes")
		}
	}
	if c && r {
		t.Schedule = "known"
		if len(t.Rules) == 0 {
			t.Schedule = "unknown"
		}
	}
	if t.Active != "active" {
		return
	}
	real, ok1 := p["NextElapseUSecRealtime"].Value().(uint64)
	mono, ok2 := p["NextElapseUSecMonotonic"].Value().(uint64)
	if !ok1 || !ok2 {
		return
	}
	var ts unix.Timespec
	if mono != 0 && mono != math.MaxUint64 && unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts) != nil {
		return
	}
	t.NextState = "unknown"
	t.Next = next(real, mono, time.Now().UnixMicro(), ts.Nano()/1000)
	if t.Next > 0 {
		t.NextState = "known"
	}
}

// systemd 已把唤醒定时器折算到 CLOCK_MONOTONIC。零和无穷大都没有确定日期。
func next(real, mono uint64, now, elapsed int64) int64 {
	const limit = 253402300800000000
	if real == 0 || real >= limit {
		real = math.MaxUint64
	}
	if mono > 0 && mono < limit {
		shifted := int64(mono) + now - elapsed
		if shifted > 0 && shifted < limit {
			real = min(real, uint64(shifted))
		}
	}
	if real == math.MaxUint64 {
		return 0
	}
	return int64(real / 1000)
}
