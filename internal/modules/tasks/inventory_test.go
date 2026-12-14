package tasks

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestLargeInventory(t *testing.T) {
	var rows []Task
	for i := 9999; i >= 0; i-- {
		row := Task{fmt.Sprintf("job-%05d.timer", i), []string{"managed", "external", "unknown"}[i%3], "active", "disabled", []string{"OnCalendar=daily"}, "known", "known", int64(100 + i/2), ""}
		switch i {
		case 2:
			row.Active = "inactive"
		case 3:
			row.NextState = "unknown"
		case 4:
			row.NextState = "failed"
		}
		rows = append(rows, row)
	}
	v := snapshot("mock", rows, false, 100)
	if !v.Partial || len(v.Items) != 10000 || len(v.Upcoming) != 5 {
		t.Fatal("inventory")
	}
	for i, r := range v.Upcoming {
		if r.Name != fmt.Sprintf("job-%05d.timer", i+5) {
			t.Fatal(r)
		}
	}
}

func TestTimeAndGaps(t *testing.T) {
	if next(4000000, 2000000, 2000000, 1000000) != 3000 || next(1000000, 2000000, 2000000, 1000000) != 1000 || next(math.MaxUint64, 0, 42, 0) != 0 {
		t.Fatal("clock")
	}
	rows := merge([]unit{{Name: "qishu-lookalike.timer", Load: "loaded", Active: "active"}}, []file{{"/etc/systemd/system/qishu-lookalike.timer", "enabled"}})
	apply(&rows[0], nil, properties{})
	if len(rows) != 1 || rows[0].Owner != "unknown" || rows[0].NextState != "failed" || rows[0].Schedule != "failed" {
		t.Fatal(rows)
	}
}

type synthetic struct{ failFiles bool }

func (synthetic) ListUnitsByPatterns(_, _ []string) ([]unit, *dbus.Error) {
	return []unit{{"runtime.timer", "secret", "loaded", "active", "waiting", "", "/runtime", 0, "", "/"}}, nil
}
func (s synthetic) ListUnitFilesByPatterns(_, _ []string) ([]file, *dbus.Error) {
	if s.failFiles {
		return nil, dbus.NewError("org.example.Unavailable", nil)
	}
	return []file{{"/usr/lib/systemd/system/vendor.timer", "disabled"}}, nil
}
func (synthetic) LoadUnit(name string) (dbus.ObjectPath, *dbus.Error) {
	return dbus.ObjectPath("/" + strings.TrimSuffix(strings.TrimSuffix(name, ".timer"), ".service")), nil
}
func (synthetic) GetAll(msg dbus.Message, kind string) (map[string]dbus.Variant, *dbus.Error) {
	obj := msg.Headers[dbus.FieldPath].Value().(dbus.ObjectPath)
	v := dbus.MakeVariant
	if kind == systemd+".Unit" {
		a := "inactive"
		if obj == "/runtime" {
			a = "active"
		}
		return properties{"NeedDaemonReload": v(false), "ActiveState": v(a), "Transient": v(obj == "/runtime"), "LoadState": v("loaded")}, nil
	}
	if kind == systemd+".Service" {
		return properties{"User": v("alex"), "Group": v("family"), "SupplementaryGroups": v([]string{"1002"})}, nil
	}
	return properties{
		"Unit": v(strings.TrimPrefix(string(obj), "/") + ".service"),
		"TimersCalendar": v([]struct {
			Kind, Rule string
			Next       uint64
		}{{"OnCalendar", "daily", 0}}),
		"TimersMonotonic": v([]struct {
			Kind           string
			Interval, Next uint64
		}{{"OnBootUSec", 1000000, 0}}),
		"NextElapseUSecRealtime":  v(uint64(time.Now().Add(time.Hour).UnixMicro())),
		"NextElapseUSecMonotonic": v(uint64(0)),
	}, nil
}

func TestPrivateBus(t *testing.T) {
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "dbus-daemon", "--session", "--nofork", "--print-address=1", "--address=unix:dir="+t.TempDir())
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); cmd.Wait() }()
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	addr = strings.TrimSpace(addr)
	conn, err := dbus.Connect(addr, dbus.WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err = conn.RequestName(systemd, 0); err != nil {
		t.Fatal(err)
	}
	if err = conn.Export(synthetic{}, "/org/freedesktop/systemd1", systemd+".Manager"); err != nil {
		t.Fatal(err)
	}
	for _, obj := range []dbus.ObjectPath{"/runtime", "/vendor"} {
		if err = conn.Export(synthetic{}, obj, "org.freedesktop.DBus.Properties"); err != nil {
			t.Fatal(err)
		}
	}
	got, err := readBus(ctx, addr)
	b, _ := json.Marshal(got)
	if err != nil || got.Partial || len(got.Items) != 2 || len(got.Upcoming) != 1 || got.Upcoming[0].Name != "runtime.timer" || got.Items[1].NextState != "na" || strings.Contains(string(b), "secret") || strings.Join(got.Items[1].Rules, ",") != "OnCalendar=daily,OnBootSec=1s" {
		t.Fatalf("%s %v", b, err)
	}
	found := map[string]string{}
	if _, err = inventoryBus(ctx, addr, func(timer, user string, groups []string) {
		if len(groups) != 2 || groups[0] != "1002" || groups[1] != "family" {
			t.Fatal(groups)
		}
		found[timer] = user
	}); err != nil || found["runtime.timer"] != "alex" || found["vendor.timer"] != "alex" {
		t.Fatal(found, err)
	}
	if err = conn.Export(synthetic{failFiles: true}, "/org/freedesktop/systemd1", systemd+".Manager"); err != nil {
		t.Fatal(err)
	}
	if _, err = inventoryBus(ctx, addr, func(string, string, []string) {}); err == nil {
		t.Fatal("missing unit files must block identity changes")
	}
	if partial, err := readBus(ctx, addr); err != nil || !partial.Partial || len(partial.Items) != 1 || partial.Items[0].Name != "runtime.timer" {
		t.Fatal(partial, err)
	}
	if err = conn.Export(nil, "/org/freedesktop/systemd1", systemd+".Manager"); err != nil {
		t.Fatal(err)
	}
	if _, err := readBus(ctx, addr); err == nil {
		t.Fatal("both sources failed")
	}
}

func TestOwnershipNeedsBothFilesAndMatchingTarget(t *testing.T) {
	const name = "qishu-demo.timer"
	v := dbus.MakeVariant
	u := properties{"Id": v(name), "FragmentPath": v("/etc/systemd/system/" + name)}
	timer := properties{"Unit": v("qishu-demo.service")}
	files := map[string]bool{"/etc/systemd/system/" + name: true}
	verified := func(path string) bool { return files[path] }
	if managed(name, u, timer, verified) {
		t.Fatal("missing service")
	}
	files["/etc/systemd/system/qishu-demo.service"] = true
	if !managed(name, u, timer, verified) {
		t.Fatal("verified pair")
	}
	timer["Unit"] = v("other.service")
	if managed(name, u, timer, verified) {
		t.Fatal("different target")
	}
}
