package shares

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

const external = "/srv/archive 192.0.2.0/24(ro,sync,subtree_check,root_squash,anonuid=1100,anongid=1200)\n"

func exportFixture(t *testing.T, fault string) (*Manager, Request, *string) {
	t.Helper()
	m := fixture(t)
	writeFixture(t, m.path("/etc/exports"), external)
	v := preview(t, m)
	if r := m.Apply(t.Context(), owner, Request{Action: "nfs", Ticket: v.Ticket, Confirmed: true, ConfirmTarget: NFS}); r.Code != "ok" {
		t.Fatal(r.Code)
	}
	live := external
	run := m.run
	reloads := 0
	m.ExportProof = func(context.Context, string) (string, error) { return "mount-and-inode", nil }
	m.run = func(ctx context.Context, name string, args ...string) (string, error) {
		if name != "exportfs" {
			return run(ctx, name, args...)
		}
		if args[0] == "-s" {
			return live, nil
		}
		if args[0] != "-ra" {
			t.Fatal("unexpected reload")
		}
		reloads++
		current, err := os.ReadFile(m.path(NFS))
		if err != nil {
			t.Fatal(err)
		}
		if reloads == 1 {
			switch fault {
			case "failure":
				return "", errors.New("failed")
			case "ignored":
				return "", nil
			case "external":
				writeFixture(t, m.path("/etc/exports"), external+"# concurrent edit\n")
			case "tamper":
				writeFixture(t, m.path(NFS), "# manual\n")
			case "live":
				live += "/srv/extra 198.51.100.22(ro,sync,root_squash)\n"
				return "", nil
			case "drift":
				live = external + strings.Replace(string(current), "ro,sync", "rw,sync", 1)
				return "", nil
			}
		}
		live = external + string(current)
		return "", nil
	}
	q := Request{Action: "exportCreate", Export: &ExportChange{Version: preview(t, m).ExportRevision, Export: Export{Path: "/srv/data", Clients: []Client{{Address: "192.0.2.1"}, {Address: "2001:db8:1::/64", Writable: true, NoRootSquash: true, Async: true}}}}}
	return m, q, &live
}
func prepareExport(t *testing.T, m *Manager, q Request) Request {
	t.Helper()
	r := m.Apply(t.Context(), owner, q)
	if r.Code != "preview" || r.Ticket == "" {
		t.Fatal(r.Code)
	}
	q.Confirmed, q.ConfirmTarget, q.Ticket = true, q.Export.Path, r.Ticket
	return q
}
func TestExportLifecycle(t *testing.T) {
	m, q, live := exportFixture(t, "")
	writeFixture(t, m.path("/srv/data/preserved"), "data")
	for _, action := range []string{"exportCreate", "exportUpdate", "exportDelete"} {
		q.Action = action
		q.Export.Version = preview(t, m).ExportRevision
		switch action {
		case "exportUpdate":
			q.Export.Clients = q.Export.Clients[:1]
			q.Export.Clients[0].Writable = true
		case "exportDelete":
			q.Export.Clients = nil
		}
		commit := prepareExport(t, m, q)
		if r := m.Apply(t.Context(), owner, commit); r.Code != "ok" || len(r.Checks) == 0 || r.Checks[0].State != "applied" {
			t.Fatal(action, r)
		}
		if r := m.Apply(t.Context(), owner, commit); r.Code != "conflict" {
			t.Fatal("replay")
		}
		if action == "exportCreate" && (!strings.Contains(*live, "(ro,sync,root_squash,subtree_check)") || !strings.Contains(*live, "(rw,async,no_root_squash,subtree_check)")) {
			t.Fatal("options")
		}
		if action == "exportUpdate" && strings.Contains(*live, "no_root_squash") {
			t.Fatal("stale authorization")
		}
		if refs := m.References(t.Context()); !refs.Complete || len(refs.UIDs) != 1 || refs.UIDs[0] != 1100 || refs.GIDs[0] != 1200 {
			t.Fatal("identity protection")
		}
	}
	if data, _ := os.ReadFile(m.path("/srv/data/preserved")); string(data) != "data" || *live != external+marker {
		t.Fatal("lost data")
	}
}
func TestExportConflicts(t *testing.T) {
	for _, fault := range []string{"target", "session", "expired", "options", "network", "parent", "same", "replacement", "manual", "unpublished", "missing"} {
		t.Run(fault, func(t *testing.T) {
			m, q, live := exportFixture(t, "")
			c := prepareExport(t, m, q)
			who := owner
			switch fault {
			case "target":
				c.ConfirmTarget = "/srv/other"
			case "session":
				who = strings.Repeat("b", 64)
			case "expired":
				g := m.grants[c.Ticket]
				g.expires = time.Now()
				m.grants[c.Ticket] = g
			case "options":
				c.Export.Clients[0].Async = true
			case "network":
				c.Export.Clients[0].Address = "2001:db8:1::1"
			case "parent", "same":
				c = q
				c.Export.Path = "/srv/archive"
				if fault == "parent" {
					c.Export.Path += "/data"
				}
			case "replacement":
				m.ExportProof = func(context.Context, string) (string, error) { return "different", nil }
			case "manual":
				writeFixture(t, m.path("/etc/exports"), external+"# changed\n")
			case "unpublished":
				*live = strings.Replace(external, "ro,", "rw,", 1)
				c = q
				c.Export.Version = preview(t, m).ExportRevision
			case "missing":
				m.ExportProof = nil
			}
			if r := m.Apply(t.Context(), who, c); r.Code != "conflict" && r.Code != "invalid" {
				t.Fatal(fault, r.Code)
			}
			if data, _ := os.ReadFile(m.path(NFS)); string(data) != marker {
				t.Fatal("changed")
			}
		})
	}
}
func TestExportRecovery(t *testing.T) {
	for _, fault := range []string{"failure", "ignored", "external", "tamper", "live", "drift"} {
		t.Run(fault, func(t *testing.T) {
			m, q, live := exportFixture(t, fault)
			c := prepareExport(t, m, q)
			r := m.Apply(t.Context(), owner, c)
			data, _ := os.ReadFile(m.path(NFS))
			other, _ := os.ReadFile(m.path("/etc/exports"))
			if fault == "failure" || fault == "ignored" {
				if r.Code != "restored" || string(data) != marker || *live != external+marker || r.Checks[0].State != "previous" {
					t.Fatal(r)
				}
			} else {
				if r.Code != "unknown" || len(r.Checks) != 2 || string(data) == marker {
					t.Fatal(r)
				}
				if saved, _ := os.ReadFile(m.path(NFS + ".previous")); string(saved) != marker {
					t.Fatal("backup lost")
				}
				if fault == "external" && !strings.Contains(string(other), "concurrent") || fault == "tamper" && string(data) != "# manual\n" || fault == "live" && !strings.Contains(*live, "extra") {
					t.Fatal("external edit lost")
				}
			}
		})
	}
}
func TestExportValidation(t *testing.T) {
	for _, a := range []string{"*", "0.0.0.0/0", "::/0", "192.0.2.1/24", "::ffff:192.0.2.1", "fe80::1%eth0", "192.0.2.5(rw)", "192.0.2.3", "192.0.2.0/25"} {
		x := Export{Path: "/srv/data", Clients: []Client{{Address: "192.0.2.0/24"}, {Address: a}}}
		if x.valid() {
			t.Fatal(a)
		}
	}
}

func TestExportAndSMBIsolation(t *testing.T) {
	m, smb := managedFixture(t)
	writeFixture(t, m.path("/etc/exports"), external)
	v := preview(t, m)
	if r := m.Apply(t.Context(), owner, Request{Action: "nfs", Confirmed: true, Ticket: v.Ticket, ConfirmTarget: NFS}); r.Code != "ok" {
		t.Fatal(r.Code)
	}
	live := external
	run := m.run
	m.run = func(ctx context.Context, name string, args ...string) (string, error) {
		if name != "exportfs" {
			return run(ctx, name, args...)
		}
		if args[0] == "-ra" {
			b, err := os.ReadFile(m.path(NFS))
			if err != nil {
				t.Fatal(err)
			}
			live = external + string(b)
		}
		return live, nil
	}
	nfs := Request{Action: "exportCreate", Export: &ExportChange{Version: preview(t, m).ExportRevision, Export: Export{Path: smb.Share.Value.Path, Clients: []Client{{Address: "192.0.2.42"}}}}}
	first := confirmShare(t, m, smb)
	other := prepareExport(t, m, nfs)
	other.Ticket = first.Ticket
	if r := m.Apply(t.Context(), owner, other); r.Code != "conflict" {
		t.Fatal("cross-protocol ticket")
	}
	if r := m.Apply(t.Context(), owner, confirmShare(t, m, smb)); r.Code != "ok" {
		t.Fatal(r.Code)
	}
	for _, action := range []string{"exportCreate", "exportDelete"} {
		nfs.Action = action
		if action == "exportDelete" {
			nfs.Export.Clients = nil
		}
		nfs.Export.Version = preview(t, m).ExportRevision
		if r := m.Apply(t.Context(), owner, prepareExport(t, m, nfs)); r.Code != "ok" {
			t.Fatal(r.Code)
		}
		state := preview(t, m)
		if len(state.Shares) != 1 || state.Shares[0] != smb.Share.Value || (len(state.Exports) == 1) != (action == "exportCreate") {
			t.Fatal("lost independent configuration")
		}
	}
}

func TestExportConfirmationBindsSMBGrants(t *testing.T) {
	m, q, live := exportFixture(t, "")
	writeFixture(t, m.path(SMB), example+include)
	s := Share{Name: "books", Path: q.Export.Path, Readers: "alice", ReadOnly: true, CreateMask: "0644", DirectoryMask: "0755"}
	writeFixture(t, m.path(smbFile), render([]Share{s}))
	r := m.Apply(t.Context(), owner, q)
	if r.Code != "preview" || len(r.Shares) != 1 || r.Shares[0] != s {
		t.Fatal("missing SMB grant in NFS preview")
	}
	q.Confirmed, q.Ticket, q.ConfirmTarget = true, r.Ticket, q.Export.Path
	s.Readers = "bob"
	writeFixture(t, m.path(smbFile), render([]Share{s}))
	if got := m.Apply(t.Context(), owner, q); got.Code != "conflict" || *live != external {
		t.Fatal("published after SMB authorization changed")
	}
}
