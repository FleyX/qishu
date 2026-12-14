package shares_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"qishu/internal/modules/identities"
	"qishu/internal/modules/shares"
)

// 仅在单独的临时 Debian 容器运行。overlay 不能证明真实挂载身份，替换目录证据回调。
func TestSMBIsolated(t *testing.T) {
	if os.Getenv("QISHU_SHARE_FIXTURE") != "disposable-debian13" {
		t.Skip("requires disposable Samba fixture")
	}
	if _, e := os.Stat("/.dockerenv"); e != nil {
		t.Fatal("not in container")
	}
	if b, e := os.ReadFile("/run/qishu-share-fixture"); e != nil || string(b) != "disposable-debian13" {
		t.Fatal("fixture missing")
	}
	m := shares.Native()
	m.ExportProof = func(_ context.Context, path string) (string, error) {
		if path != "/srv/data" {
			return "", os.ErrPermission
		}
		return path, nil
	}
	m.IdentityProof = identities.ShareProof
	apply := func(q shares.Request, want string) shares.Result {
		t.Helper()
		r := m.Apply(t.Context(), strings.Repeat("a", 64), q)
		if r.Code != want {
			t.Fatalf("%s expected %s got %s", q.Action, want, r.Code)
		}
		return r
	}
	inspect := func() shares.Result { return apply(shares.Request{Action: "preview"}, "preview") }
	first := inspect()
	if first.SMB.State == "ready" {
		apply(shares.Request{Action: "smb", Confirmed: true, Ticket: first.Ticket, ConfirmTarget: shares.SMB}, "ok")
	}
	s := shares.Share{Name: "books", Path: "/srv/data", Comment: "Books", Readers: "alice", Writers: "+team", CreateMask: "0640", DirectoryMask: "0750", Browseable: true}
	change := func(action string) {
		t.Helper()
		q := shares.Request{Action: action, Share: &shares.ShareChange{Revision: inspect().ShareRevision, Value: s}}
		q.Ticket = apply(q, "preview").Ticket
		q.Confirmed = true
		q.ConfirmTarget = s.Name
		apply(q, "ok")
		t.Log(action)
	}
	client := func(user, name, command, want string) {
		t.Helper()
		args := []string{"//127.0.0.1/" + name, "-c", command}
		if user == "" {
			args = append(args, "-N")
		} else {
			args = append(args, "-A", "/run/"+user)
		}
		out, e := exec.CommandContext(t.Context(), "/usr/bin/smbclient", args...).CombinedOutput()
		if !strings.Contains(string(out), want) || want == "" && (e != nil || strings.Contains(string(out), "NT_STATUS_")) {
			t.Fatalf("%s %s %s expected %s", user, name, command, want)
		}
	}
	check := func(path string, mode os.FileMode) {
		t.Helper()
		i, e := os.Stat("/srv/data/" + path)
		if e != nil || i.Mode().Perm() != mode {
			t.Fatalf("%s mode expected %o got %v", path, mode, i)
		}
	}
	read := func(user, name string) {
		t.Helper()
		client(user, name, "get sample /run/copy", "")
		if b, _ := os.ReadFile("/run/copy"); string(b) != "sample\n" {
			t.Fatal("read")
		}
		os.Remove("/run/copy")
	}
	change("shareCreate")
	read("alice", "books")
	client("alice", "books", "put /srv/archive/sample denied", "NT_STATUS_ACCESS_DENIED")
	client("bob", "books", "put /srv/archive/sample saved", "")
	client("bob", "books", "mkdir nested", "")
	check("saved", 0640)
	check("nested", 0750)
	client("eve", "books", "ls", "NT_STATUS_ACCESS_DENIED")
	client("", "books", "ls", "NT_STATUS_ACCESS_DENIED")
	if os.Chmod("/srv/data", 0755) != nil {
		t.Fatal("chmod")
	}
	client("bob", "books", "put /srv/archive/sample denied", "NT_STATUS_ACCESS_DENIED")
	if os.Chmod("/srv/data", 0777) != nil {
		t.Fatal("chmod")
	}
	s.Browseable = false
	s.Inherit = true
	s.Readers = "+team"
	s.Writers = "alice"
	change("shareUpdate")
	read("bob", "books")
	client("eve", "books", "ls", "NT_STATUS_ACCESS_DENIED")
	client("bob", "books", "put /srv/archive/sample denied", "NT_STATUS_ACCESS_DENIED")
	client("alice", "books", "mkdir inherited", "")
	check("inherited", 0777)
	read("alice", "archive")
	s.ReadOnly = true
	s.Readers = "+team alice"
	s.Writers = ""
	change("shareUpdate")
	client("alice", "books", "put /srv/archive/sample denied", "NT_STATUS_ACCESS_DENIED")
	change("shareDelete")
	client("alice", "books", "ls", "NT_STATUS_BAD_NETWORK_NAME")
	read("alice", "archive")
	history := apply(shares.Request{Action: "smbHistory"}, "preview")
	if len(history.Versions) != 4 {
		t.Fatal("missing history")
	}
	q := shares.Request{Action: "smbRestore", Version: history.Versions[2].ID}
	r := apply(q, "preview")
	if r.Before != "" || !strings.Contains(r.After, "write list = +team") {
		t.Fatal("missing diff")
	}
	q.Ticket, q.Confirmed, q.ConfirmTarget = r.Ticket, true, q.Version
	apply(q, "ok")
	read("alice", "books")
	client("alice", "books", "put /srv/archive/sample denied", "NT_STATUS_ACCESS_DENIED")
	client("bob", "books", "put /srv/archive/sample restored", "")
	client("eve", "books", "ls", "NT_STATUS_ACCESS_DENIED")
	check("restored", 0640)
	check("saved", 0640)
	if _, err := os.Stat("/srv/data/denied"); !os.IsNotExist(err) {
		t.Fatal("unexpected write")
	}
}
