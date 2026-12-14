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
	f := taskFrame{Share: &shareFrame{"/var/lib/qishu", hash, shares.Request{Action: "smb", Confirmed: true, Ticket: hash, ConfirmTarget: shares.SMB}}, Deadline: now.Add(time.Second)}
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
	f.Share.Query.Share.Value.Shadow = "auto-0123456789abcdef"
	check(true)
	f.Share.Query.Share.Value.Shadow = "%Y\nvalid users = eve"
	check(false)
	f.Share.Query.Share.Value.Shadow = "detect"
	f.Share.Query.Share.Value.Comment = "unsafe\nguest ok = yes"
	check(false)
	f.Share.Query.Share.Value.Comment = ""
	f.Share.Query.Confirmed = true
	f.Share.Query.Ticket = hash
	f.Share.Query.ConfirmTarget = "other"
	check(false)
	f.Share.Query.ConfirmTarget = "books"
	check(true)

	smb := f.Share.Query
	f.Share.Query = shares.Request{Action: "exportUpdate", Export: &shares.ExportChange{Version: hash, Export: shares.Export{Path: "/srv/data", Clients: []shares.Client{{Address: "192.0.2.8", NoRootSquash: true}}}}, Confirmed: true, Ticket: hash, ConfirmTarget: "/srv/data"}
	check(true)
	f.Share.Query.ConfirmTarget = "/srv/wrong"
	check(false)
	f.Share.Query.ConfirmTarget = "/srv/data"
	f.Share.Query.Export.Clients[0].Address = "*"
	check(false)
	f.Share.Query.Export.Clients[0].Address = "192.0.2.8"
	f.Share.Query.Share = smb.Share
	check(false)
	smb.Export = f.Share.Query.Export
	f.Share.Query = smb
	check(false)
	f.Share.Query.Export = nil
	check(true)
	for _, proto := range []string{"smb", "nfs"} {
		f.Share.Query = shares.Request{Action: proto + "History"}
		check(true)
		f.Share.Query.Share = smb.Share
		check(false)
		f.Share.Query = shares.Request{Action: proto + "Restore", Version: "1", Confirmed: true, Ticket: hash, ConfirmTarget: "1"}
		check(true)
		f.Share.Query.ConfirmTarget = "2"
		check(false)
		f.Share.Query.Version = "2"
		f.Share.Private = ""
		check(false)
		f.Share.Private = "/var/lib/qishu"
	}
	f.Deadline = now
	check(false)
}
