package directories

import (
	"context"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func tree(t *testing.T) (*Manager, Frame, string) {
	m, f, p := fixture(t)
	f.Query.Scope = "all"
	f.Query.FileMode = "0020"
	f.Query.FileRemove = "0000"
	for _, d := range []string{"/child", "/.private", "/acl"} {
		if err := os.Mkdir(p+d, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p+d+"/file", nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	data := []byte{2, 0, 0, 0, 1, 0, 7, 0, 255, 255, 255, 255, 2, 0, 4, 0, 234, 3, 0, 0, 4, 0, 5, 0, 255, 255, 255, 255, 16, 0, 5, 0, 255, 255, 255, 255, 32, 0, 1, 0, 255, 255, 255, 255}
	if err := unix.Setxattr(p+"/acl", "system.posix_acl_default", data, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p+"/child", p+"/link"); err != nil {
		t.Fatal(err)
	}
	return m, f, p
}

func TestRecursiveScope(t *testing.T) {
	for _, scope := range []string{"all", "directories", "files"} {
		t.Run(scope, func(t *testing.T) {
			m, f, p := tree(t)
			if err := os.Mkdir(p+"/mount", 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p+"/mount/child", nil, 0600); err != nil {
				t.Fatal(err)
			}
			m.scanChild = func(fd int, name string) (int, bool, stat, string) {
				if name == "mount" {
					return -1, false, stat{}, "mount"
				}
				return child(fd, name)
			}
			f.Query.Scope = scope
			if scope == "directories" {
				f.Query.FileMode = ""
				f.Query.FileRemove = ""
			}
			r := m.Apply(t.Context(), f)
			if r.Code != "preview" || r.Summary.Skipped != 4 || r.Summary.Reasons["mount"] != 1 || r.Summary.Reasons["acl"] != 1 || r.Summary.Reasons["link"] != 1 || r.Summary.Root != (scope == "all") {
				t.Fatal(r)
			}
			f.Query.Target = f.Query.Path
			f.Query.Confirmed = true
			f.Query.Ticket = r.Ticket
			for i := 0; i < 4; i++ {
				r = m.Apply(t.Context(), f)
				if r.Code != "more" {
					break
				}
				f.Query.Step = true
				f.Query.Ticket = r.Ticket
			}
			if r.Code != "ok" || r.Summary.Remaining != 0 || r.Summary.Success != r.Summary.Changed {
				t.Fatal(r)
			}
			checkMode(t, p+"/acl/file", 0600)
			checkMode(t, p+"/mount/child", 0600)
			checkMode(t, p+"/.private/file", 0600)
			if scope == "all" {
				checkMode(t, p, 02771)
			} else {
				checkMode(t, p, 02751)
			}
			if scope == "files" {
				checkMode(t, p+"/child", 02700)
			} else {
				checkMode(t, p+"/child", 02720)
			}
			if scope == "directories" {
				checkMode(t, p+"/child/file", 0600)
			} else {
				checkMode(t, p+"/child/file", 0620)
			}
		})
	}
}

func TestRecursiveStops(t *testing.T) {
	for _, kind := range []string{"expired", "snapshot", "guid", "replace", "identity", "failure", "unknown", "baseline"} {
		t.Run(kind, func(t *testing.T) {
			m, f, p := tree(t)
			f.Query.Snapshot = kind == "snapshot" || kind == "guid"
			m.snapshot = func(context.Context, string) bool {
				if kind == "guid" {
					open := m.open
					m.open = func(ctx context.Context, q Request) (int, node, string) {
						fd, n, c := open(ctx, q)
						n.Evidence = "changed"
						return fd, n, c
					}
					return true
				}
				return false
			}
			f = preview(t, m, f)
			f.Query.Target = f.Query.Path
			switch kind {
			case "expired":
				g := m.grants[f.Query.Ticket]
				g.expires = time.Now().Add(-time.Hour)
				m.grants[f.Query.Ticket] = g
			case "baseline":
				if err := os.Chmod(p+"/child/file", 0400); err != nil {
					t.Fatal(err)
				}
			}
			r := m.Apply(t.Context(), f)
			switch kind {
			case "expired", "baseline":
				if r.Code != "stale" {
					t.Fatal(r)
				}
			case "snapshot", "guid":
				if r.Code != "unknown" || r.Summary.Stop != "snapshot" {
					t.Fatal(r)
				}
			default:
				if r.Code != "more" {
					t.Fatal(r)
				}
				f.Query.Step = true
				f.Query.Ticket = r.Ticket
				switch kind {
				case "replace":
					if err := os.Rename(p+"/child/file", p+"/child/old"); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(p+"/child/file", nil, 0600); err != nil {
						t.Fatal(err)
					}
					if m.Apply(t.Context(), f).Code != "stale" {
						t.Fatal("replacement accepted")
					}
					checkMode(t, p+"/child/file", 0600)
				case "identity":
					m.resolve = func(string, string) (int, int, bool) { return -1, -1, false }
					if m.Apply(t.Context(), f).Code != "identity" {
						t.Fatal("identity")
					}
				case "unknown":
					m.change = func(int, uint32) error { return nil }
					if r = m.Apply(t.Context(), f); r.Code != "unknown" || r.Summary.Unknown != 1 || r.Summary.Remaining != 2 {
						t.Fatal(r)
					}
				case "failure":
					m.change = func(int, uint32) error { return unix.EPERM }
					r = m.Apply(t.Context(), f)
					if r.Code != "more" || r.Summary.Failed != 1 || len(r.Summary.Failures) != 1 {
						t.Fatal(r)
					}
					m.change = unix.Fchmod
					for i := 0; i < 2; i++ {
						f.Query.Ticket = r.Ticket
						r = m.Apply(t.Context(), f)
					}
					if r.Code != "partial" || r.Summary.Success != 2 {
						t.Fatal(r)
					}
					checkMode(t, p+"/child/file", 0600)
					checkMode(t, p, 02771)
					return
				}
			}
			checkMode(t, p, 02751)
			checkMode(t, p+"/child", 02700)
		})
	}
}
