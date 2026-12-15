package shares

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const example = "[global]\n[archive]\nvalid users = sam @media\nforce group = media\n"
const exports = "/srv/archive 192.0.2.0/24(ro,anonuid=1100,anongid=1200)\n"

var owner = strings.Repeat("a", 64)

func writeFixture(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0755); err != nil {
		t.Fatal(err)
	}
}
func fixture(t *testing.T) *Manager {
	t.Helper()
	m := &Manager{host: host{root: t.TempDir(), uid: uint32(os.Getuid())}}
	for _, name := range []string{"/usr/bin/testparm", "/usr/bin/smbcontrol", "/usr/bin/smbclient", "/usr/sbin/smbd", "/usr/sbin/exportfs", "/usr/sbin/rpc.nfsd"} {
		writeFixture(t, m.path(name), "")
	}
	writeFixture(t, m.path(SMB), example)
	writeFixture(t, m.path("/etc/exports"), exports)
	writeFixture(t, m.path("/proc/fs/nfsd/threads"), "8")
	m.run = func(_ context.Context, name string, args ...string) (string, error) {
		switch name {
		case "testparm":
			data, err := os.ReadFile(args[1])
			if err != nil {
				return "", err
			}
			if strings.HasSuffix(string(data), include) {
				return strings.TrimSuffix(string(data), include) + "include = " + smbFile + "\n", nil
			}
			return string(data), nil
		case "smbcontrol":
			return "PONG from pid 11", nil
		case "smbclient":
			return "IPC|IPC$|service\nDisk|archive|archive", nil
		case "exportfs":
			data, err := os.ReadFile(m.path("/etc/exports"))
			return string(data), err
		default:
			t.Fatal("unexpected command")
			return "", nil
		}
	}
	return m
}
func preview(t *testing.T, m *Manager) Result {
	t.Helper()
	r := m.Apply(t.Context(), owner, Request{Action: "preview"})
	data, err := json.Marshal(r)
	var out Result
	if err != nil || json.Unmarshal(data, &out) != nil || out.View == nil || r.Code != "preview" {
		t.Fatal("exchange")
	}
	return out
}
func commit(t *testing.T, m *Manager, ticket string) string {
	return m.Apply(t.Context(), owner, Request{Action: "smb", Confirmed: true, Ticket: ticket, ConfirmTarget: SMB}).Code
}
func TestIndependentOnboarding(t *testing.T) {
	m := fixture(t)
	before := preview(t, m)
	if !before.SMB.ready() || !before.NFS.ready() || !before.Refs.Complete || before.Refs.Users[0] != "sam" || before.Refs.Groups[0] != "media" || before.Refs.UIDs[0] != 1100 || before.Refs.GIDs[0] != 1200 {
		t.Fatal(before.View)
	}
	if commit(t, m, before.Ticket) != "ok" || commit(t, m, before.Ticket) != "conflict" {
		t.Fatal("commit, replay")
	}
	next := preview(t, m)
	if next.SMB.State != "managed" || !next.NFS.ready() {
		t.Fatal(next.View)
	}
	if r := m.Apply(t.Context(), owner, Request{Action: "nfs", Confirmed: true, Ticket: next.Ticket, ConfirmTarget: NFS}); r.Code != "ok" {
		t.Fatal(r.Code)
	}
	after := preview(t, m)
	if after.Ticket != "" || after.SMB.State != "managed" || after.NFS.State != "managed" {
		t.Fatal(after.View)
	}
	for path, want := range map[string]string{SMB: example + include, SMB + ".qishu-original": example, smbFile: marker, NFS: marker, "/etc/exports": exports} {
		if data, err := os.ReadFile(m.path(path)); err != nil || string(data) != want {
			t.Fatal(path)
		}
	}
}
func TestGrantAndExternalChanges(t *testing.T) {
	m := fixture(t)
	r := preview(t, m)
	if m.Apply(t.Context(), strings.Repeat("b", 64), Request{Action: "smb", Confirmed: true, Ticket: r.Ticket, ConfirmTarget: SMB}).Code != "conflict" {
		t.Fatal("session")
	}
	if m.Apply(t.Context(), owner, Request{Action: "smb", Confirmed: true, Ticket: r.Ticket, ConfirmTarget: NFS}).Code != "invalid" {
		t.Fatal("target")
	}
	g := m.grants[r.Ticket]
	g.expires = time.Now()
	m.grants[r.Ticket] = g
	if commit(t, m, r.Ticket) != "conflict" {
		t.Fatal("expired")
	}
	for _, path := range []string{SMB, "/etc/exports", "/etc/exports.d/manual.exports"} {
		r = preview(t, m)
		writeFixture(t, m.path(path), "# changed")
		if commit(t, m, r.Ticket) != "conflict" {
			t.Fatal(path)
		}
	}
	if _, err := os.Stat(m.path(smbFile)); !os.IsNotExist(err) {
		t.Fatal("unexpected write")
	}
}
func TestProtectUnknown(t *testing.T) {
	for _, path := range []string{smbFile, NFS, SMB + ".qishu-original"} {
		m := fixture(t)
		writeFixture(t, m.path(path), "# external")
		r := preview(t, m)
		if r.Refs.Complete || path == NFS && r.NFS.State != "conflict" || path != NFS && r.SMB.State != "conflict" {
			t.Fatal(path)
		}
	}
	m := fixture(t)
	if err := os.MkdirAll(filepath.Dir(m.path(smbFile)), 0755); err != nil {
		t.Fatal(err)
	}
	if os.Symlink(m.path("/etc/exports"), m.path(smbFile)) != nil {
		t.Fatal("link")
	}
	if preview(t, m).SMB.State != "conflict" {
		t.Fatal("link")
	}
}
func TestServiceAndReferenceStates(t *testing.T) {
	m := fixture(t)
	writeFixture(t, m.path(SMB), "[global]\n")
	writeFixture(t, m.path("/etc/exports"), "")
	if r := preview(t, m); !r.Refs.Complete || len(r.SMB.Entries)+len(r.NFS.Entries) != 0 {
		t.Fatal("empty")
	}
	writeFixture(t, m.path(SMB), "[homes]\nvalid users = %S")
	if m.References(t.Context()).Complete {
		t.Fatal("dynamic")
	}
	if os.Remove(m.path("/usr/bin/testparm")) != nil {
		t.Fatal("fixture")
	}
	m.run = func(context.Context, string, ...string) (string, error) { return "", os.ErrPermission }
	r := preview(t, m)
	if r.SMB.Service != "missing" || r.NFS.Service != "denied" || r.Ticket != "" || r.Refs.Complete {
		t.Fatal(r.View)
	}
}
func TestRecoveryEvidence(t *testing.T) {
	for _, mode := range []string{"invalid", "restored", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			m := fixture(t)
			r := preview(t, m)
			run := m.run
			reloads := 0
			m.run = func(ctx context.Context, name string, args ...string) (string, error) {
				if name == "testparm" && strings.HasSuffix(args[1], ".qishu-original") && mode == "invalid" {
					return "", errors.New("invalid")
				}
				if name == "smbcontrol" && args[1] == "reload-config" {
					reloads++
				}
				if name == "smbclient" && reloads == 1 {
					if mode == "unknown" {
						writeFixture(t, m.path(SMB), "# external")
					}
					return "IPC|IPC$|service", nil
				}
				return run(ctx, name, args...)
			}
			if code := commit(t, m, r.Ticket); code != mode {
				t.Fatal(code)
			}
			data, err := os.ReadFile(m.path(SMB))
			if err != nil {
				t.Fatal(err)
			}
			if mode == "unknown" {
				if string(data) != "# external" || reloads != 1 {
					t.Fatal("lost external change")
				}
			} else {
				if string(data) != example || mode == "restored" && reloads != 2 {
					t.Fatal("restore")
				}
				if _, err := os.Stat(m.path(smbFile)); !os.IsNotExist(err) {
					t.Fatal("orphan")
				}
			}
		})
	}
}

func TestExternalEvidence(t *testing.T) {
	m := fixture(t)
	writeFixture(t, m.path(SMB), "[homes]\npath = /srv/%U\n")
	if m.References(t.Context()).Complete {
		t.Fatal("dynamic path")
	}
	if err := os.Symlink(m.path("/etc"), filepath.Dir(m.path(smbFile))); err != nil {
		t.Fatal(err)
	}
	if preview(t, m).SMB.State != "conflict" {
		t.Fatal("parent")
	}
	for _, raw := range []string{"/srv/a\n", "/srv/a *(rw)", "/srv/a 192.0.2.1(anonuid=5x)", "/srv/a 192.0.2.1(unknown)"} {
		writeFixture(t, m.path("/etc/exports"), raw)
		if preview(t, m).NFS.State != "conflict" {
			t.Fatal("unexpected rules")
		}
	}
	m = fixture(t)
	run := m.run
	m.run = func(ctx context.Context, name string, args ...string) (string, error) {
		if name == "exportfs" {
			return strings.ReplaceAll(exports, "1100", "1101"), nil
		}
		return run(ctx, name, args...)
	}
	if r := preview(t, m); r.NFS.State != "conflict" || r.Refs.Complete || len(r.Refs.UIDs) != 2 {
		t.Fatal("runtime drift")
	}
}
func TestNFSChangedDuringVerification(t *testing.T) {
	m := fixture(t)
	r := preview(t, m)
	run := m.run
	m.run = func(ctx context.Context, name string, args ...string) (string, error) {
		if name == "smbclient" {
			if _, err := os.Stat(m.path(NFS)); err == nil {
				writeFixture(t, m.path("/etc/exports"), exports+"# manual change\n")
			}
		}
		return run(ctx, name, args...)
	}
	if result := m.Apply(t.Context(), owner, Request{Action: "nfs", Confirmed: true, Ticket: r.Ticket, ConfirmTarget: NFS}); result.Code != "unknown" {
		t.Fatal(result.Code)
	}
	if data, _ := os.ReadFile(m.path("/etc/exports")); string(data) != exports+"# manual change\n" {
		t.Fatal("lost external edits")
	}
}

func TestInventoryDoesNotIssueGrant(t *testing.T) {
	m := fixture(t)
	r := m.Apply(t.Context(), owner, Request{Action: "list"})
	if r.Code != "ok" || r.View == nil || r.Ticket != "" || len(m.grants) != 0 {
		t.Fatal("inventory issued grant or failed")
	}
	for _, q := range []Request{{Action: "list", Confirmed: true}, {Action: "list", Ticket: owner}, {Action: "list", Share: &ShareChange{}}} {
		if q.Valid() {
			t.Fatal("unexpected list parameter")
		}
	}
}
