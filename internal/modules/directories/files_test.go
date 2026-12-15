package directories

import (
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func grantFixture(t *testing.T, m *Manager, f Frame) Frame {
	t.Helper()
	f.Query = Request{Action: "grant", Path: "/srv/data", User: "owner", Group: "users", Mode: "0750", FileMode: "0640"}
	r := m.Apply(t.Context(), preview(t, m, f))
	if r.Code != "ok" || r.Proof == "" {
		t.Fatal(r)
	}
	f.Query = Request{Action: "browse", Path: f.Query.Path, Proof: r.Proof, Revision: strings.Repeat("x", 26)}
	return f
}

func TestFileBoundary(t *testing.T) {
	m, f, p := fixture(t)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(os.Mkdir(p+"/sub", 0755))
	must(os.Symlink("sub", p+"/alias"))
	must(os.WriteFile(p+"/note", []byte("abc"), 0600))
	f = grantFixture(t, m, f)
	r := m.Apply(t.Context(), f)
	if r.Code != "ok" || len(r.Entries) != 3 {
		t.Fatal(r)
	}
	for _, entry := range r.Entries {
		switch entry.Name {
		case "alias":
			if entry.Kind != "link" || entry.Identity != "" {
				t.Fatal(entry)
			}
		case "sub":
			f.Query.Identity = entry.Identity
		case "note":
			if entry.Size != 3 || entry.Mode != "0600" {
				t.Fatal(entry)
			}
		}
	}
	for _, path := range []string{"alias", "../other", "/etc", "sub/..", "sub//x", ".zfs"} {
		f.Query.Relative = path
		if got := m.Apply(t.Context(), f); got.Code == "ok" || len(got.Entries) != 0 {
			t.Fatal(path, got)
		}
	}
	f.Query.Relative = "sub"
	if got := m.Apply(t.Context(), f); got.Code != "ok" {
		t.Fatal(got)
	}
	must(os.Rename(p+"/sub", p+"/old"))
	must(os.Mkdir(p+"/sub", 0755))
	if got := m.Apply(t.Context(), f); got.Code != "stale" {
		t.Fatal(got)
	}
	f.Query.Relative, f.Query.Identity = "", ""
	must(os.Rename(p, p+"-old"))
	must(os.Mkdir(p, 0755))
	if got := m.Apply(t.Context(), f); got.Code != "stale" {
		t.Fatal(got)
	}
}

func TestIsolatedNestedMount(t *testing.T) {
	if os.Getenv("QISHU_TEST_MOUNT_NS") != "1" {
		t.Skip("需在隔离用户及挂载命名空间运行")
	}
	m, f, p := fixture(t)
	if err := os.MkdirAll(p+"/parent/nested", 0700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount(p+"/parent/nested", p+"/parent/nested", "", unix.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	defer unix.Unmount(p+"/parent/nested", 0)
	f = grantFixture(t, m, f)
	search := searchFrame(t, m, f)
	if r := m.Apply(t.Context(), search); r.Code != "ok" || len(r.Entries) != 1 || r.Entries[0].Name != "parent" {
		t.Fatal(r)
	}
	for _, action := range []string{"trash", "destroy"} {
		if got := m.Apply(t.Context(), writeFrame(t, m, f, action, "parent", "")); got.Code != "unsafe" {
			t.Fatal(action, got.Code)
		}
	}
	transfer := writeFrame(t, m, f, "copy", "parent", "other")
	transfer.Query.DestinationRoot, transfer.Query.DestinationRevision, transfer.Query.DestinationProof = f.Query.Path, f.Query.Revision, f.Query.Proof
	if r := m.Apply(t.Context(), transfer); r.Code != "unsafe" {
		t.Fatal(r)
	}
	move := writeFrame(t, m, f, "move", "parent", "other")
	if r := m.Apply(t.Context(), move); r.Code == "preview" {
		t.Fatal(r)
	}
	sub := f
	sub.Query.Relative, sub.Query.Identity = "parent", move.Query.Identity
	if got := m.Apply(t.Context(), sub); got.Code != "ok" || len(got.Entries) != 0 {
		t.Fatal(got)
	}
	var st unix.Stat_t
	if err := unix.Stat(p+"/parent/nested", &st); err != nil {
		t.Fatal(err)
	}
	op := writeFrame(t, m, f, "newFile", "", "note")
	op.Query.Relative = "parent/nested"
	op.Query.Identity = childIdentity(op.Query, "parent/nested", st)
	if got := m.Apply(t.Context(), op); got.Code != "unsafe" {
		t.Fatal(got)
	}
	f.Query.Relative = "parent/nested"
	f.Query.Identity = childIdentity(f.Query, "parent/nested", st)
	if got := m.Apply(t.Context(), f); got.Code != "stale" {
		t.Fatal(got)
	}
}
