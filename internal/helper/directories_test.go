package helper

import (
	"context"
	"encoding/json/v2"
	"net"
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
	f.Directory.Query.Scope = "all"
	f.Directory.Query.FileMode = "0020"
	f.Directory.Query.FileRemove = "0000"
	check(false)
	f.Directory.Query.Target = "/other"
	check(false)
	f.Directory.Query.Target = "/data"
	check(true)
	f.Directory.Query.FileMode = "2020"
	check(false)
	f.Directory.Query.FileMode = "0020"
	f.Request = &tasks.Request{}
	check(false)
	f.Request = nil
	f.Directory.Query = directories.Request{Action: "search", Path: "/data", Revision: strings.Repeat("x", 26), Identity: f.Directory.Owner, Proof: f.Directory.Owner, Filter: &directories.SearchFilter{}, Confirmed: true}
	check(true)
	f.Directory.Query.Confirmed = false
	check(false)
	f.Directory.Query.Confirmed = true
	f.Deadline = now
	check(false)
	f.Deadline = now.Add(29 * time.Minute)
	check(false)
	q := &f.Directory.Query
	q.Action, q.Filter, q.Confirmed, q.Relative = "copy", nil, false, "old"
	q.DestinationRoot, q.DestinationRevision, q.Destination = q.Path, q.Revision, "new"
	check(false)
	q.DestinationProof = q.Proof
	check(true)
	f.Deadline = now.Add(31 * time.Minute)
	check(false)
}

func TestSearchDisconnect(t *testing.T) {
	addr := &net.UnixAddr{Name: t.TempDir() + "/search", Net: "unix"}
	l, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	client, err := net.DialUnix("unix", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := l.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if client.CloseWrite() != nil || searchDisconnected(server) {
		t.Fatal("half close")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go watchSearch(ctx, server, cancel)
	client.Close()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("search still running")
	}
}
