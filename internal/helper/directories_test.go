package helper

import (
	"encoding/json/v2"
	"qishu/internal/modules/directories"
	"qishu/internal/modules/tasks"
	"strings"
	"testing"
	"time"
)

func TestDirectoryFrame(t *testing.T) {
	now := time.Now()
	f := taskFrame{Directory: &directories.Frame{Owner: strings.Repeat("b", 64), Query: directories.Request{Action: "inspect", Path: "/data/family"}}, Deadline: now.Add(time.Second)}
	check := func(want bool) {
		t.Helper()
		b, e := json.Marshal(f)
		if _, ok := decodeEditor(b, now); e != nil || ok != want {
			t.Fatal(string(b))
		}
	}
	check(false)
	f.Directory.Admin = true
	check(true)
	f.Directory.Query.Path = "/etc/qishu"
	check(false)
	f.Directory.Query = directories.Request{Action: "adjust", Path: "/data", Mode: "0020", Remove: "0000", Ticket: strings.Repeat("a", 26)}
	check(false)
	f.Directory.Query.Confirmed = true
	check(true)
	f.Request = &tasks.Request{}
	check(false)
	f.Request = nil
	f.Deadline = now
	check(false)
}
