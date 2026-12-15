package helper

import (
	"encoding/json/v2"
	"qishu/internal/modules/packages"
	"qishu/internal/modules/power"
	"qishu/internal/modules/processes"
	"qishu/internal/modules/tasks"
	"strings"
	"testing"
	"time"
)

func TestPackageFrameBoundary(t *testing.T) {
	now := time.Now()
	f := taskFrame{Deadline: now.Add(time.Second), Package: &packages.Frame{Action: "status", Owner: strings.Repeat("a", 64)}}
	check := func(want bool) {
		t.Helper()
		body, _ := json.Marshal(f)
		if _, ok := decodeEditor(body, now); ok != want {
			t.Fatalf("accepted=%v", ok)
		}
	}
	check(true)
	f.Request = &tasks.Request{}
	check(false)
	f.Request = nil
	f.Process = &processes.Frame{}
	check(false)
	f.Process = nil
	f.Power = &power.Frame{}
	check(false)
	f.Power = nil
	f.Package.Action = "upgrade"
	check(false)
	f.Package.Query = packages.Request{Action: "all"}
	f.Package.Target = "demo:amd64=2"
	f.Package.Digest = strings.Repeat("b", 64)
	f.Package.Ticket = strings.Repeat("A", 26)
	check(true)
	f.Package.Target = "--command=2"
	check(false)
	f.Package.Target = "demo:amd64=2"
	f.Deadline = now
	check(false)
}
