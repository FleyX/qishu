package directories

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

func searchFrame(t *testing.T, m *Manager, f Frame) Frame {
	t.Helper()
	r := m.Apply(t.Context(), f)
	if r.Code != "ok" {
		t.Fatal(r)
	}
	f.Query.Action = "search"
	f.Query.Identity = r.Identity
	f.Query.Filter = &SearchFilter{}
	f.Query.Confirmed = true
	return f
}

func TestFileSearch(t *testing.T) {
	m, f, p := fixture(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(p+"/sub/deep", 0700))
	must(os.Symlink("sub", p+"/alias"))
	for _, name := range []string{"sub/deep/Note.txt", "sub/.note", "sub/note�", "sub/note\xff", "other"} {
		must(os.WriteFile(p+"/"+name, []byte("abc"), 0600))
	}
	stamp := time.UnixMilli(1700000000123)
	must(os.Chtimes(p+"/sub/deep/Note.txt", stamp, stamp))
	browse := grantFixture(t, m, f)
	f = searchFrame(t, m, browse)
	run := func(want ...string) {
		t.Helper()
		r := m.Apply(t.Context(), f)
		if r.Code != "ok" || len(r.Entries) != len(want) {
			t.Fatal(r)
		}
		for i, e := range r.Entries {
			if e.Name != want[i] || e.Identity != "" {
				t.Fatal(e)
			}
		}
	}
	size, ms := int64(3), stamp.UnixMilli()
	f.Query.Filter = &SearchFilter{Name: "NOTE", Kind: "file", MinSize: &size, MaxSize: &size, From: &ms, Until: &ms}
	run("sub/deep/Note.txt")
	ms++
	run()
	ms--
	size--
	run()
	f.Query.Filter = &SearchFilter{Kind: "link"}
	run("alias")
	for _, e := range m.Apply(t.Context(), browse).Entries {
		if e.Name == "sub" {
			browse.Query.Relative = "sub"
			browse.Query.Identity = e.Identity
		}
	}
	f = searchFrame(t, m, browse)
	f.Query.Filter = &SearchFilter{Kind: "file"}
	run("deep/Note.txt")
	bad := f
	bad.Query.Confirmed = false
	old := m.open
	m.open = func(ctx context.Context, q Request) (int, node, string) {
		t.Fatal("unconfirmed access")
		return old(ctx, q)
	}
	if m.Apply(t.Context(), bad).Code != "invalid" {
		t.Fatal("confirmation")
	}
	m.open = old
	must(os.Rename(p+"/sub", p+"/old"))
	must(os.Mkdir(p+"/sub", 0700))
	if r := m.Apply(t.Context(), f); r.Code != "stale" || len(r.Entries) != 0 {
		t.Fatal(r)
	}
}

func TestSearchBoundAndCancellation(t *testing.T) {
	m, f, p := fixture(t)
	for i := range 105 {
		if err := os.WriteFile(fmt.Sprintf("%s/%d", p, i), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	f = searchFrame(t, m, grantFixture(t, m, f))
	if r := m.Apply(t.Context(), f); r.Code != "ok" || !r.More || len(r.Entries) != 100 {
		t.Fatal(r)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	old := m.open
	m.open = func(ctx context.Context, q Request) (int, node, string) { cancel(); return old(ctx, q) }
	if r := m.Apply(ctx, f); r.Code == "ok" || len(r.Entries) != 0 {
		t.Fatal(r)
	}
}
