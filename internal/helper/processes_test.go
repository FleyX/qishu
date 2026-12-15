package helper

import (
	"encoding/json/v2"
	"qishu/internal/modules/power"
	"qishu/internal/modules/processes"
	"qishu/internal/modules/services"
	"qishu/internal/modules/tasks"
	"strings"
	"testing"
	"time"
)

func TestProcessFrame(t *testing.T) {
	now := time.Now()
	f := taskFrame{Process: &processes.Frame{Owner: strings.Repeat("a", 64), Query: processes.Request{Action: "summary"}}, Deadline: now.Add(time.Second)}
	check := func(want bool) {
		t.Helper()
		b, e := json.Marshal(f)
		if _, ok := decodeEditor(b, now); e != nil || ok != want {
			t.Fatalf("frame %s %v", b, e)
		}
	}
	check(true)
	f.Process.Query = processes.Request{Action: "terminate", PID: 42, Start: 100, Identity: strings.Repeat("a", 64)}
	check(false)
	f.Process.Admin = true
	check(true)
	f.Process.Query.Ticket = strings.Repeat("A", 26)
	f.Process.Query.Confirmed = true
	check(true)
	f.Process.Query.Action = "force"
	check(false)
	f.Process.Target = "42@100"
	check(true)
	f.Request = &tasks.Request{}
	check(false)
	f.Request = nil
	f.Service = &services.Frame{Owner: f.Process.Owner, Query: services.Request{Action: "list"}}
	check(false)
	f.Service = nil
	f.Power = &power.Frame{Owner: f.Process.Owner, Admin: true, Query: power.Request{Action: "poweroff"}}
	check(false)
	f.Power = nil
	check(true)
	f.Deadline = now
	check(false)
}
