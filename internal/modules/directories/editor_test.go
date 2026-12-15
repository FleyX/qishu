package directories

import (
	"encoding/json/v2"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestTextEditor(t *testing.T) {
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	write := func(v string) {
		t.Helper()
		if e := os.WriteFile(p+"/note", []byte(v), 0640); e != nil {
			t.Fatal(e)
		}
	}
	check := func(name, want string) {
		t.Helper()
		b, e := os.ReadFile(p + "/" + name)
		if e != nil || string(b) != want {
			t.Fatal(name, e)
		}
	}
	apply := func(op Frame, code string) Result {
		t.Helper()
		r := m.Apply(t.Context(), op)
		if r.Code != code {
			t.Fatalf("%s: %s want %s", op.Query.Action, r.Code, code)
		}
		return r
	}
	for _, v := range []string{"a\x00", "\xff", "x\r\ny\n", "\r"} {
		write(v)
		apply(writeFrame(t, m, f, "openText", "note", ""), "unsupportedText")
	}
	write(strings.Repeat("x", textLimit+1))
	apply(writeFrame(t, m, f, "openText", "note", ""), "tooLarge")
	write(bom + "中文\r\n")
	op := writeFrame(t, m, f, "openText", "note", "")
	open := apply(op, "ok")
	draft := "draft\n"
	op.Query.Action = "saveText"
	op.Query.Version = open.Version
	op.Query.Draft = &draft
	other := op
	other.Owner = strings.Repeat("b", 64)
	apply(other, "stale")
	save := op
	save.Query.Ticket = apply(op, "preview").Ticket
	save.Query.Confirmed = true
	write("external")
	conflict := apply(save, "conflict")
	check("note", "external")
	save.Query.Action = "overwriteText"
	save.Query.Ticket = conflict.Ticket
	apply(save, "invalid")
	save.Query.Target = save.Query.FullPath()
	write("latest")
	conflict = apply(save, "conflict")
	check("note", "latest")
	if *conflict.Text != "latest" {
		t.Fatal("wrong version")
	}
	save.Query.Ticket = conflict.Ticket
	// 强确认已通过，历史暂存期间第三方再次改写时不得交换。
	copyVersion := m.copyVersion
	m.copyVersion = func(dst io.Writer, src io.Reader) (int64, error) {
		n, err := copyVersion(dst, src)
		m.copyVersion = copyVersion
		write("during staging")
		return n, err
	}
	apply(save, "stale")
	check("note", "during staging")
	save.Query.Ticket = apply(op, "conflict").Ticket
	apply(save, "ok")
	apply(save, "stale")
	check("note", bom+"draft\r\n")
	list := f
	list.Query.Action = "archive"
	record := apply(list, "ok").Archive.Records[0]
	list.Query.Action = "restore"
	list.Query.Relative = "note"
	list.Query.Record = record.ID
	if r := commitArchive(t, m, list); r.Code != "ok" {
		t.Fatal(r.Code)
	}
	check("note", "during staging")
	op = writeFrame(t, m, f, "openText", "note", "")
	open = apply(op, "ok")
	op.Query.Action = "saveTextAs"
	op.Query.Destination = "copy"
	op.Query.Version = open.Version
	op.Query.Draft = &draft
	defaults := writeFrame(t, m, f, "newFile", "", "copy").Query
	op.Query.User, op.Query.Group, op.Query.DefaultIDs, op.Query.Mode = defaults.User, defaults.Group, defaults.DefaultIDs, defaults.Mode
	if r := commitArchive(t, m, op); r.Code != "ok" {
		t.Fatal(r.Code)
	}
	check("copy", draft)
	var copied unix.Stat_t
	if err := unix.Stat(p+"/copy", &copied); err != nil || copied.Mode&07777 != 0640 || int(copied.Uid) != unix.Geteuid() || int(copied.Gid) != unix.Getegid() {
		t.Fatal("unexpected copy permissions", err)
	}
	check("note", "during staging")
	apply(op, "unsafe")
	op = writeFrame(t, m, f, "openText", "note", "")
	open = apply(op, "ok")
	op.Query.Action = "saveText"
	op.Query.Version = open.Version
	op.Query.Draft = &draft
	if r := commitArchive(t, m, op); r.Code != "ok" {
		t.Fatal(r.Code)
	}
	check("note", draft)
	apply(op, "stale")
	if e := os.Rename(p+"/note", p+"/original"); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(p+"/original", p+"/note"); e != nil {
		t.Fatal(e)
	}
	apply(op, "stale")
	check("original", draft)
}
func TestEditorMount(t *testing.T) {
	if os.Getenv("QISHU_TEST_MOUNT_NS") != "1" {
		t.Skip("需隔离挂载")
	}
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	if e := os.WriteFile(p+"/note", []byte("before"), 0600); e != nil {
		t.Fatal(e)
	}
	op := writeFrame(t, m, f, "openText", "note", "")
	r := m.Apply(t.Context(), op)
	if r.Code != "ok" {
		t.Fatal(r.Code)
	}
	if e := unix.Mount(p+"/note", p+"/note", "", unix.MS_BIND, ""); e != nil {
		t.Fatal(e)
	}
	defer unix.Unmount(p+"/note", 0)
	if got := m.Apply(t.Context(), op); got.Text != nil || got.Code == "ok" {
		t.Fatal(got.Code)
	}
	draft := "after"
	op.Query.Action = "saveText"
	op.Query.Version = r.Version
	op.Query.Draft = &draft
	if got := m.Apply(t.Context(), op); got.Text != nil || got.Ticket != "" {
		t.Fatal(got.Code)
	}
}

func TestEditorACL(t *testing.T) {
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	if e := os.WriteFile(p+"/note", []byte("before"), 0600); e != nil {
		t.Fatal(e)
	}
	op := writeFrame(t, m, f, "openText", "note", "")
	r := m.Apply(t.Context(), op)
	if r.Code != "ok" {
		t.Fatal(r.Code)
	}
	data := []byte{2, 0, 0, 0, 1, 0, 7, 0, 255, 255, 255, 255, 2, 0, 4, 0, 0, 0, 0, 0, 4, 0, 5, 0, 255, 255, 255, 255, 16, 0, 5, 0, 255, 255, 255, 255, 32, 0, 1, 0, 255, 255, 255, 255}

	if e := unix.Setxattr(p+"/note", "system.posix_acl_access", data, 0); e != nil {
		t.Fatal(e)
	}
	if got := m.Apply(t.Context(), op); got.Text != nil || got.Code != "acl" {
		t.Fatal(got.Code)
	}
	draft := "after"
	op.Query.Action = "saveText"
	op.Query.Version = r.Version
	op.Query.Draft = &draft
	if got := m.Apply(t.Context(), op); got.Text != nil || got.Ticket != "" || got.Code != "acl" {
		t.Fatal(got.Code)
	}
	if b, e := os.ReadFile(p + "/note"); e != nil || string(b) != "before" {
		t.Fatal(e)
	}
}

func TestEditorEmptyFrame(t *testing.T) {
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	if e := os.WriteFile(p+"/note", nil, 0600); e != nil {
		t.Fatal(e)
	}
	op := writeFrame(t, m, f, "openText", "note", "")
	r := m.Apply(t.Context(), op)
	data, e := json.Marshal(r)
	var got Result
	if e != nil || json.Unmarshal(data, &got) != nil || got.Text == nil || *got.Text != "" {
		t.Fatal("empty file lost")
	}
	op.Query.Action = "saveText"
	op.Query.Version = got.Version
	if op.Valid() {
		t.Fatal("missing draft")
	}
	op.Query.Draft = got.Text
	data, e = json.Marshal(op)
	var decoded Frame
	if e != nil || json.Unmarshal(data, &decoded) != nil || !decoded.Valid() {
		t.Fatal("empty draft lost")
	}
	if r := commitArchive(t, m, decoded); r.Code != "ok" {
		t.Fatal(r.Code)
	}
	if v, c := encodeDraft(strings.Repeat("\n", textLimit/2), "1C"); c != "tooLarge" || v != "" {
		t.Fatal("encoded size")
	}
}

func TestEditorPublishRevalidation(t *testing.T) {
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	if err := os.WriteFile(p+"/note", []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	op := writeFrame(t, m, f, "openText", "note", "")
	op.Query.Version = m.Apply(t.Context(), op).Version
	op.Query.Action = "saveTextAs"
	draft := "new"
	op.Query.Draft = &draft
	op.Query.Destination = "copy"
	defaults := writeFrame(t, m, f, "newFile", "", "copy").Query
	op.Query.User, op.Query.Group, op.Query.DefaultIDs, op.Query.Mode = defaults.User, defaults.Group, defaults.DefaultIDs, defaults.Mode
	resolve := m.resolve
	for _, change := range []string{"uid", "gid", "missing"} {
		calls := 0
		m.resolve = func(user, group string) (int, int, bool) {
			calls++
			uid, gid, ok := resolve(user, group)
			if calls == 3 {
				switch change {
				case "uid":
					uid++
				case "gid":
					gid++
				case "missing":
					ok = false
				}
			}
			return uid, gid, ok
		}
		if r := commitArchive(t, m, op); r.Code != "stale" || calls != 3 {
			t.Fatal(change, r.Code, calls)
		}
		if _, err := os.Stat(p + "/copy"); !os.IsNotExist(err) {
			t.Fatal(change, err)
		}
	}
	dir, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	perm := Permissions{unix.Geteuid(), unix.Getegid(), "0640"}
	if r := publishText(int(dir.Fd()), "copy", draft, perm, time.Time{}, func() bool { return true }); r.Code != "stale" {
		t.Fatal(r.Code)
	}
	if _, err := os.Stat(p + "/copy"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(p + "/note"); err != nil || string(b) != "original" {
		t.Fatal("original changed")
	}
}
