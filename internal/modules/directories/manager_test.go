package directories

import (
	"context"
	"golang.org/x/sys/unix"
	"os"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) (*Manager, Frame, string) {
	t.Helper()
	p := t.TempDir() + "/data"
	if e := os.Mkdir(p, 0750); e != nil {
		t.Fatal(e)
	}
	if e := unix.Chmod(p, 02751); e != nil {
		t.Fatal(e)
	}
	m := Native()
	m.resolve = func(string, string) (int, int, bool) { return unix.Geteuid(), unix.Getegid(), true }
	m.open = func(_ context.Context, q Request) (int, node, string) {
		target := p
		if q.Path == "/srv/data/new" && q.Action != "create" {
			target += "/new"
		}
		fd, e := unix.Open(target, flags, 0)
		if e != nil {
			return -1, node{}, "unsafe"
		}
		s, c := metadata(fd)
		return fd, node{s, "local", "mount", false}, c
	}
	return m, Frame{strings.Repeat("a", 64), true, Request{Action: "adjust", Path: "/srv/data", Mode: "0020", Remove: "0000"}}, p
}
func preview(t *testing.T, m *Manager, f Frame) Frame {
	t.Helper()
	r := m.Apply(t.Context(), f)
	if r.Code != "preview" || r.Next == nil || r.Ticket == "" {
		t.Fatalf("%+v", r)
	}
	f.Query.Confirmed = true
	f.Query.Ticket = r.Ticket
	return f
}
func checkMode(t *testing.T, p string, want uint32) {
	t.Helper()
	var s unix.Stat_t
	if unix.Stat(p, &s) != nil || s.Mode&07777 != want {
		t.Fatalf("mode %o want %o", s.Mode, want)
	}
}
func TestCurrentOnly(t *testing.T) {
	m, f, p := fixture(t)
	os.Mkdir(p+"/child", 0700)
	checkMode(t, p+"/child", 02700)
	q := preview(t, m, f)
	checkMode(t, p, 02751)
	if r := m.Apply(t.Context(), q); r.Code != "ok" || r.Current.Mode != "2771" {
		t.Fatalf("%+v", r)
	}
	checkMode(t, p, 02771)
	checkMode(t, p+"/child", 02700)
	if m.Apply(t.Context(), q).Code != "stale" {
		t.Fatal("replay")
	}
	f.Query = Request{Action: "replace", Path: "/srv/data", Mode: "0700"}
	if m.Apply(t.Context(), preview(t, m, f)).Code != "ok" {
		t.Fatal("replace")
	}
	checkMode(t, p, 0700)
	f.Query = Request{Action: "create", Path: "/srv/data/new", Mode: "2750", User: "alex", Group: "family"}
	if r := m.Apply(t.Context(), preview(t, m, f)); r.Code != "ok" {
		t.Fatal(r)
	}
	checkMode(t, p+"/new", 02750)
	checkMode(t, p, 0700)
}
func TestRejectChanges(t *testing.T) {
	for _, kind := range []string{"directory", "mount", "session", "parameter", "expired", "admin", "identity"} {
		t.Run(kind, func(t *testing.T) {
			m, f, p := fixture(t)
			q := preview(t, m, f)
			switch kind {
			case "directory":
				os.Rename(p, p+"old")
				os.Mkdir(p, 0700)
				unix.Chmod(p, 02751)
			case "mount":
				open := m.open
				m.open = func(ctx context.Context, q Request) (int, node, string) {
					fd, n, c := open(ctx, q)
					n.Evidence = "changed"
					return fd, n, c
				}
			case "session":
				q.Owner = strings.Repeat("b", 64)
			case "parameter":
				q.Query.Mode = "0777"
			case "expired":
				g := m.grants[q.Query.Ticket]
				g.expires = time.Now()
				m.grants[q.Query.Ticket] = g
			case "admin":
				q.Admin = false
			case "identity":
				m.resolve = func(string, string) (int, int, bool) { return -1, -1, false }
			}
			if c := m.Apply(t.Context(), q).Code; c != "stale" && c != "invalid" && c != "identity" {
				t.Fatal(c)
			}
			checkMode(t, p, 02751)
		})
	}
}
func TestACL(t *testing.T) {
	for _, kind := range []string{"access", "default"} {
		m, f, p := fixture(t)
		q := preview(t, m, f)
		name := "system.posix_acl_" + kind
		data := []byte{2, 0, 0, 0, 1, 0, 7, 0, 255, 255, 255, 255, 2, 0, 4, 0, 234, 3, 0, 0, 4, 0, 5, 0, 255, 255, 255, 255, 16, 0, 5, 0, 255, 255, 255, 255, 32, 0, 1, 0, 255, 255, 255, 255}
		if e := unix.Setxattr(p, name, data, 0); e != nil {
			t.Fatal(e)
		}
		if m.Apply(t.Context(), q).Code != "acl" || m.Apply(t.Context(), f).Code != "acl" {
			t.Fatal(kind)
		}
		browse := grantFixture(t, m, f)
		if got := m.Apply(t.Context(), browse); got.Code != "ok" {
			t.Fatal(got)
		}
		if err := os.WriteFile(p+"/source", nil, 0600); err != nil {
			t.Fatal(err)
		}
		transfer := writeFrame(t, m, browse, "copy", "source", "target")
		transfer.Query.DestinationRoot, transfer.Query.DestinationRevision, transfer.Query.DestinationProof = browse.Query.Path, browse.Query.Revision, browse.Query.Proof
		if r := m.Apply(t.Context(), transfer); r.Code != "unsafe" {
			t.Fatal(r)
		}
		if _, err := os.Stat(p + "/target"); !os.IsNotExist(err) {
			t.Fatal(err)
		}
		search := searchFrame(t, m, browse)
		if r := m.Apply(t.Context(), search); r.Code != "ok" {
			t.Fatal(r)
		}
		b := make([]byte, len(data))
		if _, e := unix.Getxattr(p, name, b); e != nil || string(b) != string(data) {
			t.Fatal("ACL changed")
		}
		checkMode(t, p, 02751)
	}
}
func TestPaths(t *testing.T) {
	for _, p := range []string{"/", "/etc", "/srv", "/home/alex", "/var/lib/qishu", "/opt/test", "/usr/local", "/data/lost+found", "/srv/../etc", "/mnt/tank/.zfs/snapshot/a", "/mnt//data"} {
		if (Request{Action: "inspect", Path: p}).Valid() {
			t.Fatal(p)
		}
	}
	n := stat{Mount: 5, Device: "8:1"}
	line := "5 1 8:1 / /srv/data rw - ext4 /dev/sda1 rw\n"
	if _, ok := checkMount(t.Context(), n, "/srv/data", line, false); !ok {
		t.Fatal("local")
	}
	ro := strings.Replace(line, " rw ", " ro ", 1)
	if _, ok := checkMount(t.Context(), n, "/srv/data", ro, true); !ok {
		t.Fatal("read-only")
	}
	for _, bad := range []string{ro, line + "1 1 8:1 / / rw - ext4 /dev/sda1 rw", strings.Replace(line, " / ", " /etc ", 1), strings.Replace(line, "ext4", "nfs", 1)} {
		if _, ok := checkMount(t.Context(), n, "/srv/data", bad, false); ok {
			t.Fatal(bad)
		}
	}
}
func TestCustomPaths(t *testing.T) {
	for _, p := range []string{"/data/family", "/vault", "/nas/photos/家庭", "/media/photos"} {
		if !(Request{Action: "inspect", Path: p}).Valid() {
			t.Fatal(p)
		}
	}
	const evidence = "pool/data\t123\t42\tyes\t/vault\t"
	for _, acl := range []string{"posix", "posixacl", "off", "nfsv4"} {
		ok, writable := zfsIdentity("pool/data", "/vault", []byte(evidence+acl+"\n"))
		if !ok || writable != strings.HasPrefix(acl, "posix") {
			t.Fatal(acl)
		}
	}
	if ok, _ := zfsIdentity("pool/data", "/other", []byte(evidence+"posix\n")); ok {
		t.Fatal("wrong mount")
	}
}
func TestNoSymlinkComponents(t *testing.T) {
	p := t.TempDir()
	if e := os.MkdirAll(p+"/data/sub", 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(p+"/data", p+"/alias"); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{p + "/alias", p + "/alias/sub"} {
		if fd, e := openDirectory(name); e == nil {
			unix.Close(fd)
			t.Fatal(name)
		}
	}
}
