package services

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"
)

func TestList(t *testing.T) {
	m := Native()
	fail := false
	m.run = func(_ context.Context, args ...string) (string, error) {
		if args[0] == "list-unit-files" {
			return "app.service enabled enabled\nbad.service disabled enabled\n", nil
		}
		if fail {
			return "", errors.New("offline")
		}
		return "bad.service loaded failed failed Bad\n", nil
	}
	r := m.list(t.Context())
	if r.Code != "ok" || len(r.Units) != 2 || r.Units[0].Active != "inactive" || r.Units[0].Boot != "enabled" || r.Units[1].Active != "failed" {
		t.Fatal(r)
	}
	fail = true
	if r = m.list(t.Context()); r.Code != "partial" || r.Units[0].Active != "unknown" {
		t.Fatal(r)
	}
}

func TestConfirmation(t *testing.T) {
	const name = "sample.service"
	p := evidence{"Id": name, "Names": name, "ActiveState": "inactive", "CanStart": "yes", "LoadState": "loaded", "NeedDaemonReload": "no", "proof": "a", "UnitFileState": "disabled"}
	writes := 0
	m := &Manager{inspect: func(context.Context, string) (evidence, error) { return maps.Clone(p), nil }, run: func(_ context.Context, args ...string) (string, error) {
		writes++
		p["ActiveState"] = "active"
		p["InvocationID"] = "new"
		return "", nil
	}}
	preview := func() Frame {
		f := Frame{Admin: true, Owner: strings.Repeat("a", 64), Query: Request{Name: name, Action: "start"}}
		r := m.Apply(t.Context(), f)
		if r.Ticket == "" {
			t.Fatal(r)
		}
		f.Query.Ticket = r.Ticket
		f.Query.Confirmed = true
		return f
	}
	f := preview()
	m.grants[f.Query.Ticket] = grant{until: time.Now().Add(-time.Second)}
	if m.Apply(t.Context(), f).Code != "changed" {
		t.Fatal("expired")
	}
	f = preview()
	f.Owner = strings.Repeat("b", 64)
	if m.Apply(t.Context(), f).Code != "changed" {
		t.Fatal("session")
	}
	f = preview()
	p["proof"] = "b"
	if m.Apply(t.Context(), f).Code != "changed" {
		t.Fatal("stale")
	}
	for _, k := range []string{"Requires", "PartOf", "ConsistsOf", "PropagatesReloadTo", "Conflicts", "OnSuccess", "OnFailure", "BoundBy", "TriggeredBy"} {
		f = preview()
		p[k] = "qishu-web.service"
		if m.Apply(t.Context(), f).Code != "unsafe" {
			t.Fatal(k)
		}
		delete(p, k)
	}
	if writes != 0 {
		t.Fatal(writes)
	}
	f = preview()
	if m.Apply(t.Context(), f).Code != "ok" || m.Apply(t.Context(), f).Code != "changed" || writes != 1 {
		t.Fatal("replay")
	}
	for _, name := range []string{"qishu-web.service", "qishu-helper.service", "qishu-nightly.service", "systemd-journald.service", "dbus.service"} {
		p["Names"] = name
		p["Id"] = name
		p["CanStop"] = "yes"
		if len(describe(name, p).Actions) != 0 {
			t.Fatal(name)
		}
	}
	for _, name := range []string{"ssh.service", "NetworkManager.service", "smbd.service", "nfs-server.service"} {
		if !Critical(name) {
			t.Fatal(name)
		}
	}
}

func TestStopEvidence(t *testing.T) {
	const name = "sample.service"
	p := evidence{"Id": name, "Names": name, "ActiveState": "active", "SubState": "running", "CanStop": "yes", "LoadState": "loaded", "NeedDaemonReload": "no", "proof": "a", "UnitFileState": "disabled", "StateChangeTimestampMonotonic": "100"}
	m := &Manager{inspect: func(context.Context, string) (evidence, error) { return maps.Clone(p), nil }, run: func(context.Context, ...string) (string, error) {
		p["ActiveState"], p["SubState"], p["StateChangeTimestampMonotonic"] = "inactive", "dead", "200"
		return "", nil
	}}
	f := Frame{Admin: true, Owner: strings.Repeat("a", 64), Query: Request{Name: name, Action: "stop"}}
	preview := m.Apply(t.Context(), f)
	if preview.Ticket == "" || preview.StopStamp != "" {
		t.Fatal(preview)
	}
	f.Query.Ticket, f.Query.Confirmed = preview.Ticket, true
	r := m.Apply(t.Context(), f)
	if r.Code != "ok" || r.StopStamp != "200" {
		t.Fatal(r)
	}
	out := map[string]Observation{}
	parseObservations("Id=sample.service\nLoadState=loaded\nActiveState=inactive\nSubState=dead\nType=simple\nStateChangeTimestampMonotonic=200", out)
	if out[name].StopStamp != r.StopStamp {
		t.Fatal(out)
	}
}
