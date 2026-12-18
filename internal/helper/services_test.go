package helper

import (
	"encoding/json/v2"
	"qishu/internal/modules/services"
	"qishu/internal/modules/tasks"
	"strings"
	"testing"
	"time"
)

func TestServiceFrame(t *testing.T) {
	now := time.Now()
	f := taskFrame{Service: &services.Frame{Owner: strings.Repeat("a", 64), Query: services.Request{Action: "list"}}, Deadline: now.Add(time.Second)}
	check := func(want bool) {
		t.Helper()
		b, e := json.Marshal(f)
		if _, ok := decodeEditor(b, now); e != nil || ok != want {
			t.Fatalf("frame %s %v", b, e)
		}
	}
	check(true)
	f.Service.Query = services.Request{Action: "stop", Name: "ssh.service"}
	check(false)
	f.Service.Admin = true
	check(true)
	f.Service.Query.Ticket = strings.Repeat("A", 26)
	f.Service.Query.Confirmed = true
	check(false)
	f.Service.Target = "ssh.service"
	check(true)
	f.Request = &tasks.Request{}
	check(false)
	f.Request = nil
	f.Deadline = now
	check(false)
}

func TestObservationFrames(t *testing.T) {
	f := taskFrame{Service: &services.Frame{Admin: true, Owner: strings.Repeat("a", 64), Query: services.Request{Action: "list"}}, Deadline: time.Now().Add(time.Second)}
	check := func(want bool) {
		t.Helper()
		b, err := json.Marshal(f)
		if err != nil || observationFrame("editor", b) != want {
			t.Fatalf("unexpected observation decision: %v", err)
		}
	}
	check(true)
	f.Service.Query = services.Request{Action: "stop", Name: "sample.service"}
	check(false)
	f.Service.Query.Action = "detail"
	check(true)
	f.Request = &tasks.Request{}
	check(false)
	for _, kind := range []string{"disk", "poolConfirm", "transfer", "future"} {
		if observationFrame(kind, nil) {
			t.Fatal(kind)
		}
	}
}
