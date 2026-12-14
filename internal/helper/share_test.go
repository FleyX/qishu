package helper

import (
	"encoding/json/v2"
	"qishu/internal/modules/shares"
	"qishu/internal/modules/tasks"
	"strings"
	"testing"
	"time"
)

func TestShareFrame(t *testing.T) {
	now := time.Now()
	hash := strings.Repeat("a", 64)
	f := taskFrame{Share: &shareFrame{hash, shares.Request{Action: "smb", Confirmed: true, Ticket: hash, ConfirmTarget: shares.SMB}}, Deadline: now.Add(time.Second)}
	check := func(want bool) {
		t.Helper()
		data, err := json.Marshal(f)
		if _, ok := decodeEditor(data, now); err != nil || ok != want {
			t.Fatal("share frame boundary")
		}
	}
	check(true)
	f.Request = &tasks.Request{}
	check(false)
	f.Request = nil
	f.Share.Query.ConfirmTarget = shares.NFS
	check(false)
	f.Share.Query = shares.Request{Action: "preview"}
	check(true)
	f.Share.Query = shares.Request{Action: "shareUpdate", Share: &shares.ShareChange{Revision: hash, Value: shares.Share{Name: "books", Path: "/srv/data", CreateMask: "0640", DirectoryMask: "0750", ReadOnly: true, Readers: "alice +team"}}}
	check(true)
	f.Share.Query.Share.Value.Comment = "unsafe\nguest ok = yes"
	check(false)
	f.Share.Query.Share.Value.Comment = ""
	f.Share.Query.Confirmed = true
	f.Share.Query.Ticket = hash
	f.Share.Query.ConfirmTarget = "other"
	check(false)
	f.Share.Query.ConfirmTarget = "books"
	check(true)
	f.Deadline = now
	check(false)
}
