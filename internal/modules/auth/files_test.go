package auth

import (
	"context"
	"strings"
	"testing"

	"qishu/internal/modules/directories"
)

func TestFileGrants(t *testing.T) {
	s, _ := fixture(t)
	s.policy.Mode = "native"
	s.policy.DataDir = "/data/panel"
	ctx := t.Context()
	token := signedIn(t, s, "test")
	call := func(q directories.Request) (directories.Result, error) {
		return s.Directories(ctx, token, "loopback", "", "", q)
	}
	list := directories.Request{Action: "roots"}
	if r, e := call(list); e != nil || len(r.Roots) != 0 {
		t.Fatal(r, e)
	}
	if e := s.Manage(ctx, token, "loopback", Mutation{Action: "create", Username: "reader", Role: "reader", NewPassword: "synthetic"}); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Directories(ctx, signedIn(t, s, "reader"), "loopback", "", "", list); e != Forbidden {
		t.Fatal(e)
	}
	q := directories.Request{Action: "grant", Path: "/data", User: "owner", Group: "team", Mode: "0750", FileMode: "0640", Confirmed: true, Ticket: strings.Repeat("x", 26)}
	if _, e := call(q); e != Forbidden {
		t.Fatal(e)
	}
	q.Path = "/data/docs"
	proof := strings.Repeat("a", 64)
	s.DirectoryOperation = func(context.Context, directories.Frame) directories.Result {
		return directories.Result{Code: "ok", Proof: proof}
	}
	if r, e := call(q); e != nil || r.Proof != "" {
		t.Fatal(r, e)
	}
	r, e := call(list)
	if e != nil || len(r.Roots) != 1 || r.Roots[0].FileMode != "0640" {
		t.Fatal(r, e)
	}
	browse := directories.Request{Action: "browse", Path: q.Path, Revision: r.Roots[0].Revision}
	revoke := directories.Request{Action: "revoke", Path: q.Path, Revision: browse.Revision, Confirmed: true}
	s.DirectoryOperation = func(_ context.Context, f directories.Frame) directories.Result {
		if f.Query.Proof != proof {
			t.Fatal(f)
		}
		s.DirectoryOperation = nil
		if _, err := call(revoke); err != nil {
			t.Fatal(err)
		}
		return directories.Result{Code: "ok", Entries: []directories.Entry{{Name: "hidden"}}}
	}
	if got, err := call(browse); err != Forbidden || len(got.Entries) != 0 {
		t.Fatal(got, err)
	}
	if got, err := call(list); err != nil || len(got.Roots) != 0 {
		t.Fatal(got, err)
	}
}
