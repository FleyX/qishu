package power

import (
	"context"
	"qishu/internal/modules/tasks"
	"strings"
	"testing"
	"time"
)

func TestPowerConfirmation(t *testing.T) {
	host, boot := "guest", strings.Repeat("a", 64)
	impact := Impact{"tasks": rows([]string{"first"}), "smb": nil}
	var calls []string
	m := Manager{identity: func() (string, string) { return host, boot }, inspect: func(context.Context) Impact { return impact }, execute: func(_ context.Context, action string) string { calls = append(calls, action); return "accepted" }}
	preview := func() Frame {
		f := Frame{Admin: true, Owner: strings.Repeat("b", 64), Query: Request{Action: "reboot"}}
		r := m.Apply(t.Context(), f)
		if r.Code != "preview" || r.Ticket == "" {
			t.Fatal(r.Code)
		}
		f.Target = r.Host
		f.Query = Request{Action: "reboot", Host: r.Host, Boot: r.Boot, Ticket: r.Ticket, Confirmed: true}
		return f
	}
	for _, change := range []func(*Frame){
		func(f *Frame) { f.Owner = boot }, func(f *Frame) { f.Target = "other" }, func(f *Frame) { f.Query.Action = "poweroff" }, func(f *Frame) { f.Query.Confirmed = false },
		func(f *Frame) { host = "other" }, func(f *Frame) { boot = strings.Repeat("e", 64) },
		func(f *Frame) { impact["tasks"] = rows([]string{"replacement"}) },
		func(f *Frame) { impact["smb"] = rows(nil) },
		func(f *Frame) { g := m.tickets[f.Query.Ticket]; g.until = time.Now(); m.tickets[f.Query.Ticket] = g },
	} {
		f := preview()
		change(&f)
		if m.Apply(t.Context(), f).Code != "expired" || len(calls) != 0 {
			t.Fatal("changed request executed")
		}
	}
	f := preview()
	if m.Apply(t.Context(), f).Code != "accepted" || m.Apply(t.Context(), f).Code != "expired" || len(calls) != 1 || calls[0] != "reboot" {
		t.Fatal(calls)
	}
}

func TestActivities(t *testing.T) {
	a := Impact{}
	plans := tasks.ProtectionEvidence{Plans: []tasks.ProtectionPlan{{Timer: "qishu-home.timer", Kind: "cloud"}}}
	var blocks []string
	for _, name := range []string{"qishu-home", "qishu-replica_x", "qishu-scrub_x", "external"} {
		blocks = append(blocks, "Id="+name+".service\nActiveState=active\nTriggeredBy="+name+".timer\nInvocationID="+strings.Repeat("a", 32))
	}
	units(a, plans, []byte(strings.Join(blocks, "\n\n")))
	if len(*a["tasks"]) != 4 || len(*a["backup"]) != 1 || len(*a["replica"]) != 1 || len(*a["storage"]) != 1 {
		t.Fatal(a)
	}
	if sessions([]byte("bad")) != nil || sessions([]byte("[]")) == nil || len(*sessions([]byte(`[{"session":"2","uid":123,"user":"guest"}]`))) != 1 {
		t.Fatal("session evidence")
	}
}

func TestIncompleteUnits(t *testing.T) {
	block := "Id=external.service\nActiveState=active\nTriggeredBy=\nInvocationID=" + strings.Repeat("a", 32)
	for _, bad := range []string{
		strings.Replace(block, "TriggeredBy=\n", "", 1),
		strings.Replace(block, "TriggeredBy=", "TriggeredBy", 1),
		block + "\nTriggeredBy=external.timer",
	} {
		a := Impact{}
		units(a, tasks.ProtectionEvidence{}, []byte(bad))
		for _, key := range []string{"tasks", "backup", "replica", "storage"} {
			if a[key] != nil {
				t.Fatal(key, bad)
			}
		}
	}
	a := Impact{}
	units(a, tasks.ProtectionEvidence{}, []byte(block))
	if a["tasks"] == nil || len(*a["tasks"]) != 0 {
		t.Fatal(a)
	}
}

func TestPartialPlansKeepDetectedActivities(t *testing.T) {
	plans := tasks.ProtectionEvidence{Partial: true}
	var blocks []string
	for _, kind := range []string{"cloud", "snapshot", "local", "pull", "push", "drill"} {
		name := "qishu-" + kind
		plans.Plans = append(plans.Plans, tasks.ProtectionPlan{Timer: name + ".timer", Kind: kind})
		blocks = append(blocks, "Id="+name+".service\nActiveState=activating\nTriggeredBy=\nInvocationID="+strings.Repeat("b", 32))
	}
	a := Impact{}
	units(a, plans, []byte(strings.Join(blocks, "\n\n")))
	for _, key := range []string{"backup", "replica", "storage"} {
		if a[key] != nil {
			t.Fatal(key)
		}
	}
	for key, count := range map[string]int{"tasks": 6, "activeBackup": 1, "activeReplica": 4, "activeStorage": 1} {
		if a[key] == nil || len(*a[key]) != count {
			t.Fatal(key)
		}
	}
}
