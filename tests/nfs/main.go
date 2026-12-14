package main

import (
	"context"
	"fmt"
	"os"
	"qishu/internal/modules/directories"
	"qishu/internal/modules/identities"
	"qishu/internal/modules/shares"
	"strings"
)

func main() {
	// 仅允许本脚本启动的隔离来宾调用原生实现。
	cmd, err := os.ReadFile("/proc/cmdline")
	if err != nil || !strings.Contains(string(cmd), "qishu_nfs_test=1") || os.Getppid() != 1 || len(os.Args) != 2 {
		os.Exit(2)
	}
	m := shares.Native()
	m.ExportProof = directories.ExportProof
	m.IdentityProof = identities.ShareProof
	ctx := context.Background()
	owner := strings.Repeat("a", 64)
	v := m.Apply(ctx, owner, shares.Request{Action: "preview"})
	if v.View == nil || v.NFS.State != "managed" || v.ExportRevision == "" {
		os.Exit(1)
	}
	q := shares.Request{Action: os.Args[1], Export: &shares.ExportChange{Version: v.ExportRevision, Export: shares.Export{Path: "/srv/data"}}}
	target := q.Export.Path
	if strings.HasPrefix(q.Action, "share") {
		q.Export = nil
		target = "books"
		q.Share = &shares.ShareChange{Revision: v.ShareRevision, Value: shares.Share{Name: target, Path: "/srv/data", Writers: "alice", CreateMask: "0644", DirectoryMask: "0755", Browseable: true}}
	} else if q.Action != "exportDelete" {
		q.Export.Clients = []shares.Client{{Address: "192.0.2.2", Writable: true}, {Address: "192.0.2.4/30"}, {Address: "2001:db8::1"}, {Address: "2001:db8:1::/64"}}
		if q.Action == "exportUpdate" {
			q.Export.Clients = append(q.Export.Clients, shares.Client{Address: "192.0.2.9", Writable: true, NoRootSquash: true, Async: true})
		}
	}
	if q.Action == "nfsRestore" || q.Action == "smbRestore" {
		q.Export = nil
		protocol, count := "nfs", 3
		if q.Action == "smbRestore" {
			protocol, count = "smb", 2
		}
		history := m.Apply(ctx, owner, shares.Request{Action: protocol + "History"})
		if len(history.Versions) != count || history.Versions[0].ID != fmt.Sprint(count) {
			os.Exit(1)
		}
		q.Version = history.Versions[0].ID
		target = q.Version
	}
	r := m.Apply(ctx, owner, q)
	if q.Action == "smbRestore" && (r.Before != "" || !strings.Contains(r.After, "write list = alice")) {
		os.Exit(1)
	}
	if q.Action == "nfsRestore" && (r.Before != "" || !strings.Contains(r.After, "192.0.2.9(rw,async,no_root_squash")) {
		os.Exit(1)
	}
	fmt.Println(q.Action, r.Code)
	if r.Code != "preview" {
		os.Exit(1)
	}
	q.Confirmed = true
	q.ConfirmTarget = target
	q.Ticket = r.Ticket
	r = m.Apply(ctx, owner, q)
	fmt.Println(q.Action, r.Code, r.Checks)
	if r.Code != "ok" {
		os.Exit(1)
	}
}
