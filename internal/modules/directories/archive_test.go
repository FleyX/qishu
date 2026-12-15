package directories

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func commitArchive(t *testing.T, m *Manager, f Frame) Result {
	t.Helper()
	r := m.Apply(t.Context(), f)
	if r.Code != "preview" {
		t.Fatal(f.Query.Action, r.Code)
	}
	f.Query.Ticket = r.Ticket
	f.Query.Confirmed = true
	if f.Query.StrongDelete() {
		f.Query.Target = f.Query.FullPath()
	}
	return m.Apply(t.Context(), f)
}
func TestArchive(t *testing.T) {
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(os.Mkdir(p+"/folder", 0700))
	must(os.WriteFile(p+"/folder/n", []byte("old"), 0640))
	apply := func(op Frame) {
		t.Helper()
		if r := commitArchive(t, m, op); r.Code != "ok" {
			t.Fatal(op.Query.Action, r.Code)
		}
	}
	list := func() Archive {
		t.Helper()
		op := f
		op.Query.Action = "archive"
		r := m.Apply(t.Context(), op)
		if r.Archive == nil {
			t.Fatal(r.Code)
		}
		return *r.Archive
	}
	trash := func() { apply(writeFrame(t, m, f, "trash", "folder", "")) }
	trash()
	a := list()
	if a.TrashBytes != 3 || a.Days != 30 || a.Versions != 20 {
		t.Fatal(a)
	}
	op := f
	op.Query.Action = "restore"
	op.Query.Relative = "folder"
	op.Query.Record = a.Records[0].ID
	must(os.Mkdir(p+"/folder", 0700))
	if m.Apply(t.Context(), op).Code == "preview" {
		t.Fatal("collision")
	}
	must(os.Remove(p + "/folder"))
	apply(op)
	b, e := os.ReadFile(p + "/folder/n")
	must(e)
	if string(b) != "old" {
		t.Fatal(string(b))
	}
	trash()
	op = f
	op.Query.Action = "emptyTrash"
	apply(op)
	if list().Count != 0 {
		t.Fatal("not empty")
	}
	must(os.WriteFile(p+"/n", []byte("abc"), 0600))
	op = writeFrame(t, m, f, "destroy", "n", "")
	r := m.Apply(t.Context(), op)
	op.Query.Ticket = r.Ticket
	op.Query.Confirmed = true
	if op.Valid() {
		t.Fatal("missing confirmation")
	}
	op.Query.Target = op.Query.FullPath()
	must(os.Rename(p+"/n", p+"/old"))
	must(os.WriteFile(p+"/n", []byte("replacement"), 0600))
	if m.Apply(t.Context(), op).Code == "ok" {
		t.Fatal("replacement")
	}
	must(os.WriteFile(p+"/"+vaultName+"/unknown", []byte("keep"), 0600))
	if m.Apply(t.Context(), writeFrame(t, m, f, "trash", "n", "")).Code == "preview" {
		t.Fatal("unowned")
	}
	if b, _ := os.ReadFile(p + "/n"); string(b) != "replacement" {
		t.Fatal("lost")
	}
}

type noSpace struct{}

func (noSpace) Read([]byte) (int, error) { return 0, unix.ENOSPC }
func TestHistory(t *testing.T) {
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	if e := os.WriteFile(p+"/n", []byte("alpha"), 0640); e != nil {
		t.Fatal(e)
	}
	replace := func(src io.Reader, code string) {
		t.Helper()
		op := writeFrame(t, m, f, "trash", "n", "")
		if r := m.ReplaceWithHistory(t.Context(), op.Query, src); r.Code != code {
			t.Fatal(r.Code)
		}
	}
	check := func(want string) {
		t.Helper()
		b, e := os.ReadFile(p + "/n")
		s, _ := os.Stat(p + "/n")
		if e != nil || string(b) != want || s.Mode().Perm() != 0640 {
			t.Fatal(string(b), e)
		}
	}
	list := func() Archive {
		op := f
		op.Query.Action = "archive"
		r := m.Apply(t.Context(), op)
		if r.Archive == nil {
			t.Fatal(r.Code)
		}
		return *r.Archive
	}
	m.copyVersion = func(dst io.Writer, src io.Reader) (int64, error) {
		n, _ := io.CopyN(dst, src, 2)
		return n, unix.ENOSPC
	}
	replace(strings.NewReader("beta"), "space")
	check("alpha")
	m.copyVersion = io.Copy
	replace(noSpace{}, "space")
	check("alpha")
	if list().Count != 0 {
		t.Fatal("partial")
	}
	replace(strings.NewReader("beta"), "ok")
	check("beta")
	a := list()
	if a.HistoryBytes != 5 {
		t.Fatal(a)
	}
	op := f
	op.Query.Action = "restore"
	op.Query.Record = a.Records[0].ID
	op.Query.Relative = "n"
	if r := commitArchive(t, m, op); r.Code != "ok" {
		t.Fatal(r.Code)
	}
	check("alpha")
	op = f
	op.Query.Action = "retention"
	op.Query.Days = 2
	op.Query.Versions = 1
	if commitArchive(t, m, op).Code != "ok" {
		t.Fatal("policy")
	}
	op = f
	op.Query.Action = "prune"
	if commitArchive(t, m, op).Code != "ok" || list().Count != 1 || list().HistoryBytes != 4 {
		t.Fatal("prune")
	}
	check("alpha")
}

func TestArchiveProtected(t *testing.T) {
	m, f, p := tree(t)
	f = grantFixture(t, m, f)
	for _, action := range []string{"trash", "destroy"} {
		op := writeFrame(t, m, f, action, "acl", "")
		if m.Apply(t.Context(), op).Code == "preview" {
			t.Fatal(action)
		}
	}
	if e := os.Symlink(p+"/acl", p+"/child/link"); e != nil {
		t.Fatal(e)
	}
	if m.Apply(t.Context(), writeFrame(t, m, f, "trash", "child", "")).Code == "preview" {
		t.Fatal("link")
	}
	if _, e := os.Stat(p + "/child/file"); e != nil {
		t.Fatal(e)
	}
}
func TestExpiredTrash(t *testing.T) {
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	for _, name := range []string{"past", "recent"} {
		if e := os.WriteFile(p+"/"+name, []byte(name), 0600); e != nil {
			t.Fatal(e)
		}
		if commitArchive(t, m, writeFrame(t, m, f, "trash", name, "")).Code != "ok" {
			t.Fatal(name)
		}
	}
	op := f
	op.Query.Action = "archive"
	a := m.Apply(t.Context(), op).Archive
	r := a.Records[1]
	if r.Relative != "past" {
		t.Fatal(a)
	}
	d, e := openDirectory(p + "/" + vaultName + "/" + r.ID)
	if e != nil {
		t.Fatal(e)
	}
	defer unix.Close(d)
	r.Created = time.Now().Add(-31 * 24 * time.Hour).UnixMilli()
	if !writeMark(d, r, unix.XATTR_REPLACE) {
		t.Fatal("mark")
	}
	prune := f
	prune.Query.Action = "prune"
	if commitArchive(t, m, prune).Code != "ok" {
		t.Fatal("cleanup")
	}
	a = m.Apply(t.Context(), op).Archive
	if a.Count != 1 || a.Records[0].Relative != "recent" {
		t.Fatal(a)
	}
	empty := f
	empty.Query.Action = "emptyTrash"
	empty.Query.Ticket = m.Apply(t.Context(), empty).Ticket
	empty.Query.Confirmed = true
	empty.Query.Target = f.Query.Path
	data := p + "/" + vaultName + "/" + a.Records[0].ID + "/data"
	if e := os.Remove(data); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(data, []byte("unknown"), 0600); e != nil {
		t.Fatal(e)
	}
	if m.Apply(t.Context(), empty).Code == "ok" {
		t.Fatal("removed replacement")
	}
	if b, _ := os.ReadFile(data); string(b) != "unknown" {
		t.Fatal("lost")
	}
}

type replaceReader struct{ run func() }

func (r replaceReader) Read([]byte) (int, error) { r.run(); return 0, io.EOF }
func TestHistoryReplacement(t *testing.T) {
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	if e := os.WriteFile(p+"/note", []byte("original"), 0640); e != nil {
		t.Fatal(e)
	}
	q := writeFrame(t, m, f, "trash", "note", "").Query
	src := replaceReader{func() {
		if e := os.Rename(p+"/note", p+"/other"); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p+"/note", []byte("new"), 0600); e != nil {
			t.Fatal(e)
		}
	}}
	if got := m.ReplaceWithHistory(t.Context(), q, src); got.Code != "stale" {
		t.Fatal(got)
	}
	for name, want := range map[string]string{"note": "new", "other": "original"} {
		if b, _ := os.ReadFile(p + "/" + name); string(b) != want {
			t.Fatal(name)
		}
	}
}

func TestHistoryIntegrity(t *testing.T) {
	for _, kind := range []string{"short", "corrupt", "vault", "record", "rewrite", "displaced"} {
		t.Run(kind, func(t *testing.T) {
			m, f, p := fixture(t)
			f = grantFixture(t, m, f)
			path := p + "/note"
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(os.WriteFile(path, []byte("alpha"), 0600))
			q := writeFrame(t, m, f, "trash", "note", "").Query
			vaultPath := p + "/" + vaultName
			record := func() string {
				list, e := os.ReadDir(vaultPath)
				must(e)
				if len(list) != 1 {
					t.Fatal(list)
				}
				return vaultPath + "/" + list[0].Name()
			}
			var src io.Reader = strings.NewReader("beta")
			want := "alpha"
			switch kind {
			case "short":
				m.copyVersion = func(w io.Writer, r io.Reader) (int64, error) { return io.CopyN(w, r, 2) }
			case "corrupt":
				m.copyVersion = func(w io.Writer, r io.Reader) (int64, error) { return io.Copy(w, strings.NewReader("omega")) }
			case "vault", "record", "rewrite":
				src = replaceReader{func() {
					if kind == "rewrite" {
						must(os.WriteFile(path, []byte("omega"), 0600))
						want = "omega"
						return
					}
					target := vaultPath
					if kind == "record" {
						target = record()
					}
					must(os.Rename(target, target+".moved"))
					must(os.Mkdir(target, 0700))
				}}
			case "displaced":
				m.renameVersion = func(a int, b string, c int, d string, flags uint) error {
					must(os.WriteFile(path, []byte("omega"), 0600))
					return unix.Renameat2(a, b, c, d, flags)
				}
				want = "beta"
			}
			got := m.ReplaceWithHistory(t.Context(), q, src)
			if got.Code == "ok" {
				t.Fatal(kind)
			}
			check := func(name, expected string) {
				t.Helper()
				b, e := os.ReadFile(name)
				must(e)
				if string(b) != expected {
					t.Fatal(name, string(b))
				}
			}
			check(path, want)
			if kind == "displaced" {
				if got.Code != "unknown" {
					t.Fatal(got.Code)
				}
				check(record()+"/data", "alpha")
				check(record()+"/next", "omega")
			}
		})
	}
}

func TestArchiveInvalidMarks(t *testing.T) {
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	if e := os.WriteFile(p+"/note", nil, 0600); e != nil {
		t.Fatal(e)
	}
	if commitArchive(t, m, writeFrame(t, m, f, "trash", "note", "")).Code != "ok" {
		t.Fatal("trash")
	}
	f.Query.Action = "archive"
	r := m.Apply(t.Context(), f).Archive.Records[0]
	path := p + "/" + vaultName
	for _, dir := range []string{path, path + "/" + r.ID} {
		var buf [8192]byte
		n, e := unix.Getxattr(dir, marker, buf[:])
		if e != nil {
			t.Fatal(e)
		}
		var fields map[string]jsontext.Value
		if json.Unmarshal(buf[:n], &fields) != nil {
			t.Fatal(dir)
		}
		reject := func() {
			b, e := json.Marshal(fields)
			if e != nil || unix.Setxattr(dir, marker, b, 0) != nil {
				t.Fatal(e)
			}
			if got := m.Apply(t.Context(), f); got.Code != "unsafe" {
				t.Fatal(string(b), got.Code)
			}
		}
		for k, val := range fields {
			delete(fields, k)
			reject()
			fields[k] = jsontext.Value("null")
			reject()
			fields[k] = val
		}
		if dir != path {
			fields["created"] = jsontext.Value("9223372036854775807")
			reject()
		}
		if e := unix.Setxattr(dir, marker, buf[:n], 0); e != nil {
			t.Fatal(e)
		}
	}
	bad := strings.Repeat("a", 26)
	if e := os.Rename(path+"/"+r.ID, path+"/"+bad); e != nil {
		t.Fatal(e)
	}
	if m.Apply(t.Context(), f).Code != "unsafe" {
		t.Fatal("id")
	}
}

func TestRecordCommitGuards(t *testing.T) {
	for _, kind := range []string{"parent", "expired", "record"} {
		t.Run(kind, func(t *testing.T) {
			m, f, p := fixture(t)
			f = grantFixture(t, m, f)
			must := func(e error) {
				t.Helper()
				if e != nil {
					t.Fatal(e)
				}
			}
			must(os.WriteFile(p+"/note", []byte("keep"), 0600))
			if commitArchive(t, m, writeFrame(t, m, f, "trash", "note", "")).Code != "ok" {
				t.Fatal("trash")
			}
			ctx := t.Context()
			q := f.Query
			q.Action = "restore"
			q.Relative = "note"
			root, n, c := m.walkWrite(ctx, q, "", true)
			if c != "ok" {
				t.Fatal(c)
			}
			defer unix.Close(root)
			v := vault{root: root, fd: -1, current: func() bool { return true }, valid: func() bool { return kind != "expired" }}
			defer v.close()
			if !v.load(ctx, root, n, q, false) {
				t.Fatal("load")
			}
			r := v.records[0]
			q.Record = r.ID
			dir := p + "/" + vaultName + "/" + r.ID
			parentFD := root
			if kind == "parent" {
				must(os.Mkdir(p+"/previous", 0700))
				var e error
				parentFD, e = openDirectory(p + "/previous")
				must(e)
				defer unix.Close(parentFD)
			} else if kind == "record" {
				q.Action = "purge"
				v.current = func() bool {
					must(os.Rename(dir, dir+".moved"))
					must(os.Mkdir(dir, 0700))
					dir += ".moved"
					return true
				}
			}
			if got := m.processRecord(ctx, q, v, r, parentFD, "note", archiveTree{}); got.Code == "ok" {
				t.Fatal(kind)
			}
			b, e := os.ReadFile(dir + "/data")
			must(e)
			if string(b) != "keep" {
				t.Fatal("lost")
			}
		})
	}
}
