package directories

import (
	"bytes"
	"context"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestStreamTransfer(t *testing.T) {
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	upload := func(policy string) Frame {
		op := writeFrame(t, m, f, "newFile", "", "note.txt")
		op.Query.Action = "upload"
		op.Query.Conflict = policy
		op.Query.Size = 3
		return op
	}
	send := func(op Frame, body string) string {
		return m.Transfer(t.Context(), op, &UploadStream{Reader: strings.NewReader(body), Authorize: func() bool { return true }}, nil).Code
	}
	check := func(name, want string) {
		t.Helper()
		b, e := os.ReadFile(p + "/" + name)
		if e != nil || string(b) != want {
			t.Fatal(name, string(b), e)
		}
	}
	if got := send(preview(t, m, upload("skip")), "old"); got != "ok" {
		t.Fatal(got)
	}
	check("note.txt", "old")
	checkMode(t, p+"/note.txt", 0640)
	if got := m.Apply(t.Context(), upload("skip")); got.Code != "skipped" {
		t.Fatal(got)
	}
	if got := send(preview(t, m, upload("rename")), "alt"); got != "ok" {
		t.Fatal(got)
	}
	check("note (1).txt", "alt")
	for _, body := range []string{"", "ab", "abcd"} {
		op := preview(t, m, upload("overwrite"))
		if send(op, body) == "ok" || send(op, "new") != "stale" {
			t.Fatal(body)
		}
		check("note.txt", "old")
	}
	if got := send(preview(t, m, upload("overwrite")), "old"); got != "ok" {
		t.Fatal(got)
	}
	open := m.open
	m.open = func(ctx context.Context, q Request) (int, node, string) {
		if err := exec.CommandContext(ctx, "true").Run(); err != nil {
			return -1, node{}, "unsafe"
		}
		return open(ctx, q)
	}
	op := preview(t, m, upload("overwrite"))
	ctx, cancel := context.WithCancel(t.Context())
	if m.Transfer(ctx, op, &UploadStream{Reader: io.MultiReader(strings.NewReader("new"), cancelReader{cancel}), Authorize: func() bool { return true }}, nil).Code == "ok" {
		t.Fatal("cancel")
	}
	check("note.txt", "old")
	history := f
	history.Query.Action = "archive"
	if r := m.Apply(t.Context(), history); r.Archive == nil || r.Archive.HistoryBytes != 3 {
		t.Fatal(r)
	}
	if got := send(preview(t, m, upload("overwrite")), "new"); got != "ok" {
		t.Fatal(got)
	}
	check("note.txt", "new")
	a := f
	a.Query.Action = "archive"
	r := m.Apply(t.Context(), a)
	if r.Archive == nil || r.Archive.HistoryBytes != 6 {
		t.Fatal(r)
	}
	get := writeFrame(t, m, f, "download", "note.txt", "")
	get.Query.Size = 3
	var b bytes.Buffer
	if r := m.Transfer(t.Context(), get, nil, &b); r.Code != "ok" || b.String() != "new" {
		t.Fatal(r, b.String())
	}
	op = preview(t, m, upload("overwrite"))
	if e := os.Rename(p+"/note.txt", p+"/saved"); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink("saved", p+"/note.txt"); e != nil {
		t.Fatal(e)
	}
	b.Reset()
	if send(op, "bad") == "ok" || m.Transfer(t.Context(), get, nil, &b).Code == "ok" || b.Len() != 0 {
		t.Fatal("replacement")
	}
	check("saved", "new")
}

type cancelReader struct{ cancel context.CancelFunc }

func (c cancelReader) Read([]byte) (int, error) { c.cancel(); return 0, io.EOF }
func TestIsolatedFileStream(t *testing.T) {
	if os.Getenv("QISHU_TEST_MOUNT_NS") != "1" {
		t.Skip("隔离挂载")
	}
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	if os.Mkdir(p+"/nested", 0700) != nil || os.WriteFile(p+"/nested/file", []byte("x"), 0600) != nil {
		t.Fatal("fixture")
	}
	if e := unix.Mount(p+"/nested", p+"/nested", "", unix.MS_BIND, ""); e != nil {
		t.Fatal(e)
	}
	defer unix.Unmount(p+"/nested", 0)
	op := writeFrame(t, m, f, "newFile", "", "test")
	op.Query.Action = "upload"
	op.Query.Conflict = "skip"
	op.Query.Relative = "nested"
	var st unix.Stat_t
	if unix.Stat(p+"/nested", &st) != nil {
		t.Fatal("stat")
	}
	op.Query.Identity = childIdentity(op.Query, "nested", st)
	if m.Apply(t.Context(), op).Code != "unsafe" {
		t.Fatal("upload")
	}
	get := f
	get.Query.Action = "download"
	get.Query.Relative = "nested/file"
	get.Query.Size = 1
	if unix.Stat(p+"/nested/file", &st) != nil {
		t.Fatal("stat")
	}
	get.Query.Identity = childIdentity(get.Query, get.Query.Relative, st)
	var b bytes.Buffer
	if m.Transfer(t.Context(), get, nil, &b).Code == "ok" || b.Len() != 0 {
		t.Fatal("download")
	}
}
func TestTransferACLAndCommit(t *testing.T) {
	m, f, p := tree(t)
	f = grantFixture(t, m, f)
	op := writeFrame(t, m, f, "newFile", "acl", "bad")
	op.Query.Action = "upload"
	op.Query.Conflict = "skip"
	if m.Apply(t.Context(), op).Code == "preview" {
		t.Fatal("ACL")
	}
	get := f
	get.Query.Action = "download"
	get.Query.Relative = "acl/file"
	var st unix.Stat_t
	if unix.Stat(p+"/acl/file", &st) != nil {
		t.Fatal("stat")
	}
	get.Query.Identity = childIdentity(get.Query, get.Query.Relative, st)
	if m.Transfer(t.Context(), get, nil, io.Discard).Code == "ok" {
		t.Fatal("ACL")
	}
	if err := os.WriteFile(p+"/file", nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"absent", "file"} {
		op = writeFrame(t, m, f, "newFile", "", name)
		op.Query.Action = "upload"
		op.Query.Conflict = "overwrite"
		op.Query.Size = 3
		denied := &UploadStream{Reader: strings.NewReader("new"), Authorize: func() bool { return false }}
		if m.Transfer(t.Context(), preview(t, m, op), denied, nil).Code == "ok" {
			t.Fatal(name)
		}
	}
	if _, e := os.Stat(p + "/absent"); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(p + "/file"); e != nil || len(b) != 0 {
		t.Fatal(e)
	}
}

// 首块写出后同 inode 改写，剩下的块必须拒绝。
type changedFile struct {
	path  string
	count int
}

func (w *changedFile) Write(b []byte) (int, error) {
	w.count += len(b)
	return len(b), os.WriteFile(w.path, bytes.Repeat([]byte("x"), 1<<20), 0600)
}
func TestDownloadChange(t *testing.T) {
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	w := &changedFile{path: p + "/file"}
	if err := os.WriteFile(w.path, make([]byte, 1<<20), 0600); err != nil {
		t.Fatal(err)
	}
	get := writeFrame(t, m, f, "download", "file", "")
	get.Query.Size = 1 << 20
	if m.Transfer(t.Context(), get, nil, w).Code == "ok" || w.count == 0 || w.count >= 1<<20 {
		t.Fatal(w.count)
	}
}

type streamWriter func([]byte) (int, error)

func (w streamWriter) Write(b []byte) (int, error) { return w(b) }

func TestDownloadBoundary(t *testing.T) {
	for _, mode := range []string{"replace", "acl"} {
		t.Run(mode, func(t *testing.T) {
			m, f, p := tree(t)
			f = grantFixture(t, m, f)
			const size = 9 << 20
			path := p + "/child/file"
			if err := os.Truncate(path, size); err != nil {
				t.Fatal(err)
			}
			get := f
			get.Query.Action = "download"
			get.Query.Relative = "child/file"
			get.Query.Size = size
			var st unix.Stat_t
			if unix.Stat(path, &st) != nil {
				t.Fatal("stat")
			}
			get.Query.Identity = childIdentity(get.Query, get.Query.Relative, st)
			count := 0
			w := streamWriter(func(b []byte) (int, error) {
				if count == 0 {
					if mode == "replace" {
						if os.Rename(p+"/child", p+"/old") != nil || os.Mkdir(p+"/child", 0700) != nil {
							t.Fatal(mode)
						}
					} else {
						data := make([]byte, 256)
						n, e := unix.Getxattr(p+"/acl", "system.posix_acl_default", data)
						if e != nil || unix.Setxattr(p+"/child", "system.posix_acl_default", data[:n], 0) != nil {
							t.Fatal(mode)
						}
					}
				}
				count += len(b)
				return len(b), nil
			})
			if r := m.Transfer(t.Context(), get, nil, w); r.Code == "ok" || count == 0 || count >= size {
				t.Fatal(r.Code, count)
			}
		})
	}
}
func TestNewUploadPublishWindow(t *testing.T) {
	m, f, p := fixture(t)
	f = grantFixture(t, m, f)
	op := writeFrame(t, m, f, "newFile", "", "fresh")
	op.Query.Action = "upload"
	op.Query.Conflict = "skip"
	op.Query.Size = 3
	locked, released := false, false
	open := m.open
	m.open = func(ctx context.Context, q Request) (int, node, string) {
		if locked {
			t.Fatal("mount check during publication")
		}
		return open(ctx, q)
	}
	src := &UploadStream{Reader: strings.NewReader("new"), Authorize: func() bool { locked = true; return true }, Published: func() {
		if _, e := os.Stat(p + "/fresh"); e != nil || !locked {
			t.Fatal(e)
		}
		locked = false
		released = true
	}}
	if r := m.Transfer(t.Context(), preview(t, m, op), src, nil); r.Code != "ok" || !released {
		t.Fatal(r)
	}
}
