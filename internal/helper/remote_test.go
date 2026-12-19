package helper

import (
	"encoding/json/v2"
	"qishu/internal/modules/remotes"
	"qishu/internal/modules/tasks"
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
	"time"
)

func TestRemoteFrame(t *testing.T) {
	now := time.Now()
	hash := strings.Repeat("a", 64)
	f := taskFrame{Remote: &remoteFrame{hash, remotes.Request{Action: "test", Name: "demo", Version: hash, Ticket: hash, Confirmed: true}}, Deadline: now.Add(time.Second)}
	check := func(want bool) {
		t.Helper()
		b, e := json.Marshal(f)
		if _, ok := decodeEditor(b, now); e != nil || ok != want {
			t.Fatal("remote frame boundary")
		}
	}
	check(false)
	f.Remote.Query.Confirmed, f.Remote.Query.Ticket = false, ""
	check(true)
	f.Remote.Query.Confirmed, f.Remote.Query.Ticket = true, hash
	f.Remote.Query.Action = "transfer"
	f.Remote.Query.Plan = remotes.Plan{Local: "/srv/qishu-sync/photos", Path: "album", Direction: "upload", Mode: "sync"}
	check(false)
	f.Remote.Query.AuthorizedTarget = "demo:album"
	check(true)
	f.Remote.Query.Direction = "download"
	check(false)
	f.Remote.Query.AuthorizedTarget = f.Remote.Query.Local
	check(true)
	f.Request = &tasks.Request{}
	check(false)
	f.Request = nil
	f.Snapshot = &zfs.SnapshotFrame{Owner: hash, SnapshotPlan: zfs.SnapshotPlan{SnapshotSpec: zfs.SnapshotSpec{Dataset: "tank", Name: "manual"}}}
	check(false)
	f.Snapshot = nil
	f.Deadline = now.Add(-time.Second)
	check(false)
}
