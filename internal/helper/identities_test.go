package helper

import (
	"encoding/json/v2"
	"qishu/internal/modules/identities"
	"qishu/internal/modules/tasks"
	"strings"
	"testing"
	"time"
)

func TestIdentityFrame(t *testing.T) {
	now := time.Now()
	f := taskFrame{Identity: &identities.Frame{Owner: strings.Repeat("a", 64), Query: identities.Request{Action: "list"}}, Deadline: now.Add(time.Second)}
	check := func(want bool) {
		t.Helper()
		b, e := json.Marshal(f)
		if _, ok := decodeEditor(b, now); e != nil || ok != want {
			t.Fatalf("frame %s %v", b, e)
		}
	}
	check(true)
	f.Identity.Query = identities.Request{Action: "group", Name: "family"}
	check(false)
	f.Identity.Admin = true
	check(true)
	f.Identity.Query.Ticket = strings.Repeat("x", 26)
	check(false)
	f.Identity.Target = "family"
	check(true)
	f.Request = &tasks.Request{}
	check(false)
	f.Request = nil
	f.Deadline = now
	check(false)
}
