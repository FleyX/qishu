package directories

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func transferFixture(t *testing.T, cross bool) (*Manager, Frame, string, string) {
	t.Helper()
	m, f, p := fixture(t)
	dst := p
	if os.Getenv("QISHU_TEST_FILE_IDS") == "1" && os.Getenv("QISHU_TEST_MOUNT_NS") == "1" {
		if err := unix.Mount("tmpfs", p, "tmpfs", unix.MS_NODEV|unix.MS_NOSUID, "size=8m,mode=0750"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := unix.Unmount(p, 0); err != nil {
				t.Error(err)
			}
		})
	}
	if cross {
		dst = t.TempDir()
		if e := unix.Mount("tmpfs", dst, "tmpfs", unix.MS_NODEV|unix.MS_NOSUID, "size=8m,mode=0750"); e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() {
			if e := unix.Unmount(dst, 0); e != nil {
				t.Error(e)
			}
		})
		open := m.open
		m.open = func(ctx context.Context, q Request) (int, node, string) {
			if q.Path != "/srv/second" {
				return open(ctx, q)
			}
			fd, e := unix.Open(dst, flags, 0)
			if e != nil {
				return -1, node{}, "unsafe"
			}
			s, c := metadata(fd)
			return fd, node{s, "local", "second", false}, c
		}
	}
	if e := os.Mkdir(p+"/tree", 0750); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p+"/tree/file", []byte("data"), 0640); e != nil {
		t.Fatal(e)
	}
	f = grantFixture(t, m, f)
	op := writeFrame(t, m, f, "copy", "tree", "result")
	q := &op.Query
	q.DestinationRoot, q.DestinationRevision, q.DestinationProof = q.Path, q.Revision, q.Proof
	if cross {
		q.DestinationRoot = "/srv/second"
		fd, n, _ := m.open(t.Context(), Request{Path: q.DestinationRoot})
		q.DestinationProof = rootProof(fd, n)
		unix.Close(fd)
	}
	return m, op, p, dst
}

func testTransfer(t *testing.T, cross bool) {
	for _, action := range []string{"copy", "relocate"} {
		t.Run(action, func(t *testing.T) {
			m, f, p, dst := transferFixture(t, cross)
			uid, gid := unix.Geteuid(), unix.Getegid()
			if os.Getenv("QISHU_TEST_FILE_IDS") == "1" && os.Getenv("QISHU_TEST_MOUNT_NS") == "1" {
				uid, gid = 1001, 1002
				if e := unix.Chown(p+"/tree/file", uid, gid); e != nil {
					t.Fatal(e)
				}
			}
			f.Query.Action = action
			r := m.Apply(t.Context(), preview(t, m, f))
			if r.Code != "ok" {
				t.Fatal(r.Code)
			}
			for _, path := range []string{dst + "/result/file", p + "/tree/file"} {
				b, e := os.ReadFile(path)
				if action == "relocate" && path == p+"/tree/file" {
					if !os.IsNotExist(e) {
						t.Fatal(e)
					}
					continue
				}
				if e != nil || string(b) != "data" {
					t.Fatal(e, string(b))
				}
				var st unix.Stat_t
				if unix.Stat(path, &st) != nil || int(st.Uid) != uid || int(st.Gid) != gid || st.Mode&07777 != 0640 {
					t.Fatal(st)
				}
			}
		})
	}
}
func TestTransfer(t *testing.T) { testTransfer(t, false) }
func TestIsolatedTransfer(t *testing.T) {
	if os.Getenv("QISHU_TEST_MOUNT_NS") != "1" {
		t.Skip("需在隔离用户及挂载命名空间运行")
	}
	testTransfer(t, true)
}
func TestTransferInterruption(t *testing.T) {
	for _, cause := range []string{"cancel", "source", "target", "replace", "space", "link", "attributes", "conflict"} {
		t.Run(cause, func(t *testing.T) {
			m, f, p, _ := transferFixture(t, false)
			f.Query.Action = "relocate"
			src, dst := p+"/tree/file", p+"/result/file"
			must := func(e error) {
				if e != nil {
					t.Fatal(e)
				}
			}
			if cause == "link" || cause == "attributes" {
				if cause == "link" {
					must(os.Symlink("file", p+"/tree/link"))
					var st unix.Stat_t
					must(unix.Stat(p+"/tree", &st))
					f.Query.Identity = childIdentity(f.Query, "tree", st)
				} else {
					must(unix.Setxattr(src, "user.test", []byte("value"), 0))
				}
				if r := m.Apply(t.Context(), f); r.Code != "unsafe" {
					t.Fatal(r)
				}
				return
			}
			op := preview(t, m, f)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			m.copyVersion = func(w io.Writer, r io.Reader) (int64, error) {
				n, e := io.Copy(w, r)
				switch cause {
				case "cancel":
					cancel()
				case "space":
					return n, unix.ENOSPC
				case "source":
					must(os.WriteFile(src, []byte("edit"), 0600))
				case "conflict":
					must(os.WriteFile(p+"/result", []byte("mine"), 0600))
				}
				return n, e
			}
			m.renameVersion = func(a int, x string, b int, y string, flags uint) error {
				e := unix.Renameat2(a, x, b, y, flags)
				if cause == "target" {
					must(os.WriteFile(dst, []byte("edit"), 0600))
				}
				if cause == "replace" {
					must(os.Rename(dst, dst+".old"))
					must(os.WriteFile(dst, []byte("data"), 0640))
				}
				return e
			}
			if r := m.Apply(ctx, op); r.Code == "ok" {
				t.Fatal(r)
			}
			if cause == "source" {
				list, err := filepath.Glob(p + "/.qishu-copy-*")
				if err != nil || len(list) != 0 {
					t.Fatal(list, err)
				}
			}
			want := "data"
			if cause == "source" {
				want = "edit"
			}
			if b, e := os.ReadFile(src); e != nil || string(b) != want {
				t.Fatal(e, string(b))
			}
			if cause == "conflict" {
				if b, e := os.ReadFile(p + "/result"); e != nil || string(b) != "mine" {
					t.Fatal(e)
				}
			}
		})
	}
}

func TestTransferSourceRemaining(t *testing.T) {
	m, f, p, _ := transferFixture(t, false)
	f.Query.Action = "relocate"
	m.unlinkSource = func(int, string, int) error { return unix.EACCES }
	if r := m.Apply(t.Context(), preview(t, m, f)); r.Code != "sourceRemaining" {
		t.Fatal(r)
	}
	for _, path := range []string{p + "/tree/file", p + "/result/file"} {
		if b, e := os.ReadFile(path); e != nil || string(b) != "data" {
			t.Fatal(e)
		}
	}
}
func TestTransferFile(t *testing.T) {
	m, f, p, _ := transferFixture(t, false)
	if e := os.Rename(p+"/tree/file", p+"/note"); e != nil {
		t.Fatal(e)
	}
	f.Query.Relative = "note"
	var s unix.Stat_t
	if e := unix.Stat(p+"/note", &s); e != nil {
		t.Fatal(e)
	}
	f.Query.Identity = childIdentity(f.Query, "note", s)
	if r := m.Apply(t.Context(), preview(t, m, f)); r.Code != "ok" {
		t.Fatal(r)
	}
	if b, e := os.ReadFile(p + "/result"); e != nil || string(b) != "data" {
		t.Fatal(e)
	}
}

func TestTransferMultiple(t *testing.T) {
	for _, cause := range []string{"space", "conflict", "scratch", "foreign", "parent", "failure", "cancel", "rewrite"} {
		t.Run(cause, func(t *testing.T) {
			m, f, p, _ := transferFixture(t, false)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			check := func(path, want string) {
				t.Helper()
				b, e := os.ReadFile(path)
				if e != nil || string(b) != want {
					t.Fatal(path, string(b), e)
				}
			}
			scratch := func() []string { v, e := filepath.Glob(p + "/.qishu-copy-*"); must(e); return v }
			for _, n := range []string{"a", "z"} {
				must(os.WriteFile(p+"/tree/"+n, []byte(n), 0640))
			}
			var st unix.Stat_t
			must(unix.Stat(p+"/tree", &st))
			f.Query.Identity = childIdentity(f.Query, "tree", st)
			f.Query.Action = "relocate"
			op := preview(t, m, f)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			copies, deletes := 0, 0
			m.copyVersion = func(w io.Writer, r io.Reader) (int64, error) {
				n, e := io.Copy(w, r)
				copies++
				if copies == 2 {
					switch cause {
					case "space":
						return n, unix.ENOSPC
					case "conflict":
						must(os.WriteFile(p+"/result", []byte("mine"), 0600))
					case "scratch", "foreign", "parent":
						d := scratch()[0]
						if cause == "parent" {
							d += "/data"
						}
						if cause != "foreign" {
							must(os.Rename(d, p+"/saved"))
							must(os.Mkdir(d, 0700))
						}
						must(os.WriteFile(d+"/mine", []byte("mine"), 0600))
						return n, unix.ENOSPC
					}
				}
				return n, e
			}
			m.unlinkSource = func(fd int, name string, flag int) error {
				deletes++
				if deletes == 2 {
					return unix.EACCES
				}
				must(unix.Unlinkat(fd, name, flag))
				if cause == "cancel" {
					cancel()
				}
				if cause == "rewrite" {
					must(os.WriteFile(p+"/result/file", []byte("changed"), 0640))
				}
				return nil
			}
			r := m.Apply(ctx, op)
			want := "unknown"
			switch cause {
			case "failure", "cancel", "rewrite":
				if cause == "failure" {
					want = "sourceRemaining"
					if deletes != 2 {
						t.Fatal(deletes)
					}
				} else if deletes != 1 {
					t.Fatal(deletes)
				}
				if _, e := os.Stat(p + "/tree/a"); !os.IsNotExist(e) {
					t.Fatal(e)
				}
				check(p+"/result/a", "a")
				check(p+"/result/z", "z")
				v := "data"
				if cause == "rewrite" {
					v = "changed"
				}
				check(p+"/result/file", v)
			default:
				if deletes != 0 {
					t.Fatal(deletes)
				}
				check(p+"/tree/a", "a")
				if cause == "conflict" {
					want = "failed"
					check(p+"/result", "mine")
				} else if _, e := os.Stat(p + "/result"); !os.IsNotExist(e) {
					t.Fatal(e)
				}
				if cause == "space" {
					want = "space"
				}
				if cause == "scratch" || cause == "foreign" || cause == "parent" {
					d := scratch()[0]
					if cause == "parent" {
						d += "/data"
						check(p+"/saved/z", "z")
					}
					if cause == "scratch" {
						check(p+"/saved/data/z", "z")
					}
					if cause == "foreign" {
						check(d+"/data/z", "z")
					}
					check(d+"/mine", "mine")
				} else if len(scratch()) != 0 {
					t.Fatal(scratch())
				}
			}
			if r.Code != want {
				t.Fatal(r.Code, want)
			}
			check(p+"/tree/file", "data")
			check(p+"/tree/z", "z")
		})
	}
}
