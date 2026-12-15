package directories

import (
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func writeFrame(t *testing.T, m *Manager, f Frame, action, relative, dest string) Frame {
	t.Helper()
	r := m.Apply(t.Context(), f)
	if r.Code != "ok" {
		t.Fatal(r)
	}
	q := &f.Query
	q.Action, q.Relative, q.Destination = action, relative, dest
	if relative == "" {
		q.Identity = r.Identity
	} else {
		for _, e := range r.Entries {
			if e.Name == relative {
				q.Identity = e.Identity
			}
		}
	}
	switch action {
	case "newDirectory", "newFile":
		q.User, q.Group = "owner", "team"
		q.DefaultIDs = fmt.Sprintf("%d:%d", unix.Geteuid(), unix.Getegid())
		q.Mode = "0640"
		if action == "newDirectory" {
			q.Mode = "0750"
		}
	case "permissions":
		q.Mode = "0600"
	}
	return f
}

func TestArrange(t *testing.T) {
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	apply := func(action, rel, dest string) {
		t.Helper()
		op := preview(t, m, writeFrame(t, m, f, action, rel, dest))
		if r := m.Apply(t.Context(), op); r.Code != "ok" {
			t.Fatal(r)
		}
		if r := m.Apply(t.Context(), op); r.Code != "stale" {
			t.Fatal(r)
		}
	}
	apply("newDirectory", "", "folder")
	apply("newFile", "", "note")
	checkMode(t, p+"/folder", 0750)
	checkMode(t, p+"/note", 0640)
	if e := os.WriteFile(p+"/note", []byte("abc"), 0600); e != nil {
		t.Fatal(e)
	}
	apply("permissions", "note", "")
	checkMode(t, p+"/note", 0600)
	apply("move", "note", "renamed")
	apply("move", "renamed", "folder/note")
	if b, e := os.ReadFile(p + "/folder/note"); e != nil || string(b) != "abc" {
		t.Fatal(e)
	}
	checkMode(t, p+"/folder/note", 0600)
}

func TestArrangeStale(t *testing.T) {
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	if e := os.WriteFile(p+"/note", nil, 0644); e != nil {
		t.Fatal(e)
	}
	for _, action := range []string{"move", "permissions"} {
		dest := ""
		if action == "move" {
			dest = "other"
		}
		op := preview(t, m, writeFrame(t, m, f, action, "note", dest))
		if e := os.Link(p+"/note", p+"/hard"); e != nil {
			t.Fatal(e)
		}
		if got := m.Apply(t.Context(), op); got.Code == "ok" {
			t.Fatal(got)
		}
		checkMode(t, p+"/hard", 0644)
		if e := os.Remove(p + "/hard"); e != nil {
			t.Fatal(e)
		}
	}
	op := preview(t, m, writeFrame(t, m, f, "newFile", "", "other"))
	m.resolve = func(string, string) (int, int, bool) { return 11111, 11111, true }
	if r := m.Apply(t.Context(), op); r.Code != "identity" {
		t.Fatal(r)
	}
	if _, e := os.Stat(p + "/other"); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}

func TestFileRecursive(t *testing.T) {
	m, f, p := tree(t)
	f = grantFixture(t, m, f)
	for _, rel := range []string{"acl", "link"} {
		op := writeFrame(t, m, f, "permissions", rel, "")
		if r := m.Apply(t.Context(), op); r.Code == "preview" {
			t.Fatal(r)
		}
	}
	op := writeFrame(t, m, f, "permissions", "child", "")
	op.Query.Scope, op.Query.FileMode, op.Query.Mode = "all", "0640", "0755"
	op = preview(t, m, op)
	op.Query.Target = op.Query.FullPath()
	r := m.Apply(t.Context(), op)
	if r.Code != "more" || r.Summary.Path != "/srv/data/child" {
		t.Fatal(r)
	}
	op.Query.Ticket, op.Query.Step = r.Ticket, true
	r = m.Apply(t.Context(), op)
	if r.Code != "more" || r.Summary.Success != 1 {
		t.Fatal(r)
	}
	checkMode(t, p+"/child/file", 0640)
	op.Query.Ticket = r.Ticket
	if e := os.Rename(p+"/child", p+"/before"); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(p+"/child", 0700); e != nil {
		t.Fatal(e)
	}
	if r = m.Apply(t.Context(), op); r.Code != "stale" || r.Summary.Remaining != 1 || len(r.Summary.Failures) != 1 || r.Summary.Failures[0] != "/srv/data/child" {
		t.Fatal(r)
	}
	checkMode(t, p+"/before/file", 0640)
}

// 仅在映射了从属 UID/GID 的私有用户和挂载命名空间中切换合成属主。
func TestIsolatedFileOwners(t *testing.T) {
	if os.Getenv("QISHU_TEST_FILE_IDS") != "1" {
		t.Skip("需隔离 UID/GID 和 tmpfs")
	}
	m, f, p := fixture(t)
	if err := unix.Mount("tmpfs", p, "tmpfs", unix.MS_NODEV|unix.MS_NOSUID, "mode=0755"); err != nil {
		t.Fatal(err)
	}
	defer unix.Unmount(p, 0)
	f = grantFixture(t, m, f)
	m.resolve = func(user, group string) (int, int, bool) {
		if user == "second" {
			return 1003, -1, true
		}
		return 1001, 1002, true
	}
	for _, a := range []string{"newFile", "newDirectory"} {
		op := writeFrame(t, m, f, a, "", a)
		op.Query.DefaultIDs = "1001:1002"
		r := m.Apply(t.Context(), preview(t, m, op))
		if r.Code != "ok" || r.Current.UID != 1001 || r.Current.GID != 1002 {
			t.Fatal(r)
		}
	}
	op := writeFrame(t, m, f, "permissions", "newFile", "")
	op.Query.User = "second"
	r := m.Apply(t.Context(), preview(t, m, op))
	if r.Code != "ok" || r.Current.UID != 1003 || r.Current.GID != 1002 || r.Current.Mode != "0600" {
		t.Fatal(r)
	}
	op = writeFrame(t, m, f, "move", "newFile", "newDirectory/name")
	if r = m.Apply(t.Context(), op); r.Code != "unsafe" {
		t.Fatal(r)
	}
}

func TestMoveCollisionAndReplacement(t *testing.T) {
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	if err := os.WriteFile(p+"/note", []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	op := preview(t, m, writeFrame(t, m, f, "move", "note", "dest"))
	if err := os.WriteFile(p+"/dest", []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if r := m.Apply(t.Context(), op); r.Code == "ok" {
		t.Fatal(r)
	}
	if b, err := os.ReadFile(p + "/dest"); err != nil || string(b) != "keep" {
		t.Fatal(err)
	}
	op = preview(t, m, writeFrame(t, m, f, "move", "note", "new"))
	if err := os.Rename(p+"/note", p+"/saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("dest", p+"/note"); err != nil {
		t.Fatal(err)
	}
	if r := m.Apply(t.Context(), op); r.Code == "ok" {
		t.Fatal(r)
	}
	if b, err := os.ReadFile(p + "/saved"); err != nil || string(b) != "source" {
		t.Fatal(err)
	}
	if _, err := os.Lstat(p + "/new"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestFileRecursiveProtectedNames(t *testing.T) {
	for _, files := range []bool{true, false} {
		m, f, p := tree(t)
		dir := p + "/child"
		if err := os.Mkdir(dir+"/d\uFFFD", 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"/f\uFFFD", "/d\uFFFD/note"} {
			if err := os.WriteFile(dir+name, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if files {
			f = grantFixture(t, m, f)
			f = writeFrame(t, m, f, "permissions", "child", "")
			f.Query.Scope, f.Query.FileMode, f.Query.Mode = "all", "0640", "0755"
		}
		f = preview(t, m, f)
		f.Query.Target = f.Query.FullPath()
		r := m.Apply(t.Context(), f)
		for i := 0; i < 12 && r.Code == "more"; i++ {
			f.Query.Step, f.Query.Ticket = true, r.Ticket
			r = m.Apply(t.Context(), f)
		}
		if r.Code != "ok" {
			t.Fatal(r)
		}
		if files {
			if r.Summary.Reasons["protected"] != 2 {
				t.Fatal(r.Summary)
			}
			checkMode(t, dir+"/file", 0640)
			checkMode(t, dir+"/f\uFFFD", 0600)
			checkMode(t, dir+"/d\uFFFD", 02700)
			checkMode(t, dir+"/d\uFFFD/note", 0600)
		} else {
			checkMode(t, dir+"/f\uFFFD", 0620)
			checkMode(t, dir+"/d\uFFFD/note", 0620)
		}
	}
}

func TestFilePermissionParentAndLink(t *testing.T) {
	m, f, p := tree(t)
	f = grantFixture(t, m, f)
	if err := os.Chmod(p+"/child", 0777); err != nil {
		t.Fatal(err)
	}
	op := writeFrame(t, m, f, "permissions", "child", "")
	op.Query.Scope, op.Query.FileMode, op.Query.Mode = "all", "0640", "0755"
	if r := m.Apply(t.Context(), op); r.Code != "unsafe" {
		t.Fatal(r)
	}
	checkMode(t, p+"/child/file", 0600)
	root := writeFrame(t, m, f, "permissions", "", "")
	root.Query.Scope, root.Query.FileMode, root.Query.Mode = "all", "0640", "0755"
	if r := m.Apply(t.Context(), root); r.Code != "preview" || r.Summary.Reasons["protected"] != 2 || r.Summary.Changed != 1 {
		t.Fatal(r, r.Summary)
	}
	if err := os.WriteFile(p+"/note", nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0777); err != nil {
		t.Fatal(err)
	}
	op = writeFrame(t, m, f, "permissions", "note", "")
	if r := m.Apply(t.Context(), op); r.Code != "unsafe" {
		t.Fatal(r)
	}
	checkMode(t, p+"/note", 0644)
	if err := os.Chmod(p, 0755); err != nil {
		t.Fatal(err)
	}
	op = preview(t, m, op)
	m.change = func(fd int, mode uint32) error {
		if err := unix.Fchmod(fd, mode); err != nil {
			return err
		}
		if err := os.Link(p+"/note", p+"/alias"); err != nil {
			t.Fatal(err)
		}
		return nil
	}
	if r := m.Apply(t.Context(), op); r.Code != "unknown" {
		t.Fatal(r)
	}
	checkMode(t, p+"/alias", 0600)
}

func TestFileRecursiveReplacementAfterChange(t *testing.T) {
	m, f, p := tree(t)
	f = grantFixture(t, m, f)
	op := writeFrame(t, m, f, "permissions", "child", "")
	op.Query.Scope, op.Query.FileMode, op.Query.Mode = "all", "0640", "0755"
	op = preview(t, m, op)
	op.Query.Target = op.Query.FullPath()
	r := m.Apply(t.Context(), op)
	if r.Code != "more" {
		t.Fatal(r)
	}
	op.Query.Ticket, op.Query.Step = r.Ticket, true
	m.change = func(fd int, mode uint32) error {
		if err := unix.Fchmod(fd, mode); err != nil {
			return err
		}
		if err := os.Rename(p+"/child/file", p+"/saved"); err != nil {
			t.Fatal(err)
		}
		return os.WriteFile(p+"/child/file", nil, 0600)
	}
	r = m.Apply(t.Context(), op)
	if r.Code != "unknown" || r.Summary.Unknown != 1 || r.Summary.Success != 0 || r.Summary.Remaining != 1 {
		t.Fatal(r, r.Summary)
	}
	checkMode(t, p+"/child/file", 0600)
	checkMode(t, p+"/saved", 0640)
}
