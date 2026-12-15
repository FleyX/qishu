package helper

import (
	"encoding/json/v2"
	"strings"
	"testing"
	"time"

	"qishu/internal/modules/power"
	"qishu/internal/modules/tasks"
)

func TestPowerFrame(t *testing.T) {
	now := time.Now()
	f := taskFrame{Power: &power.Frame{Owner: strings.Repeat("a", 64), Admin: true, Query: power.Request{Action: "poweroff"}}, Deadline: now.Add(time.Second)}
	check := func(want bool) {
		t.Helper()
		b, e := json.Marshal(f)
		if _, ok := decodeEditor(b, now); e != nil || ok != want {
			t.Fatalf("frame validity %v, expected %v", ok, want)
		}
	}
	check(true)
	f.Power.Admin = false
	check(false)
	f.Power.Admin = true
	f.Power.Query.Action = "suspend"
	check(false)
	f.Power.Query = power.Request{Action: "reboot", Boot: strings.Repeat("c", 64), Host: "guest", Ticket: strings.Repeat("b", 64), Confirmed: true}
	check(false)
	f.Power.Target = "guest"
	check(true)
	f.Request = &tasks.Request{}
	check(false)
	f.Request = nil
	f.Deadline = now
	check(false)
}
