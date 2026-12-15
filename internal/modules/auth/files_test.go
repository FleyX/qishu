package auth

import (
	"context"
	"strings"
	"testing"
	"time"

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
		return directories.Result{Code: "ok", Proof: proof, Next: &directories.Permissions{UID: 1001, GID: 1002}}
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
	create := directories.Request{Action: "newFile", Path: q.Path, Revision: browse.Revision, Identity: proof, Destination: "note"}
	s.DirectoryOperation = func(_ context.Context, f directories.Frame) directories.Result {
		if !f.Valid() || f.Query.Proof != proof || f.Query.DefaultIDs != "1001:1002" || f.Query.Mode != "0640" || f.Query.User != "owner" || f.Query.Group != "team" {
			t.Fatal(f)
		}
		return directories.Result{Code: "preview"}
	}
	if got, err := call(create); err != nil || got.Code != "preview" {
		t.Fatal(got, err)
	}
	saveAs := create
	saveAs.Action, saveAs.Relative, saveAs.Version, saveAs.Draft = "saveTextAs", "source", "0L"+proof+proof, new(string)
	if got, err := call(saveAs); err != nil || got.Code != "preview" {
		t.Fatal(got.Code, err)
	}
	forged := create
	forged.Mode = "0777"
	if _, err := call(forged); err != Invalid {
		t.Fatal(err)
	}
	archive := directories.Request{Action: "archive", Path: q.Path, Revision: browse.Revision}
	destroy := directories.Request{Action: "destroy", Path: q.Path, Revision: browse.Revision, Identity: proof, Relative: "note", Confirmed: true, Ticket: q.Ticket}
	if _, err := call(destroy); err != Confirmation {
		t.Fatal(err)
	}
	if _, err := s.Directories(ctx, token, "loopback", "synthetic", q.Path, destroy); err != Confirmation {
		t.Fatal(err)
	}
	s.DirectoryOperation = func(_ context.Context, f directories.Frame) directories.Result {
		if !f.Valid() || f.Query.Target != destroy.FullPath() || f.Query.Proof != proof {
			t.Fatal(f)
		}
		return directories.Result{Code: "ok"}
	}
	if got, err := s.Directories(ctx, token, "loopback", "synthetic", destroy.FullPath(), destroy); err != nil || got.Code != "ok" {
		t.Fatal(got, err)
	}
	editor := destroy
	editor.Action = "overwriteText"
	editor.Version = "0L" + proof + proof
	editor.Draft = new(string)
	if _, err := call(editor); err != Confirmation {
		t.Fatal(err)
	}
	if got, err := s.Directories(ctx, token, "loopback", "synthetic", editor.FullPath(), editor); err != nil || got.Code != "ok" {
		t.Fatal(err)
	}
	step := directories.Frame{Admin: true, Owner: proof, Query: directories.Request{Action: "permissions", Path: q.Path, Relative: "folder", Revision: browse.Revision, Proof: proof, Identity: proof, Mode: "0750", Scope: "all", FileMode: "0640", Step: true, Confirmed: true, Target: q.Path + "/folder", Ticket: q.Ticket}}
	s.DirectoryOperation = func(_ context.Context, f directories.Frame) directories.Result {
		if !f.Valid() || f != step {
			t.Fatal(f)
		}
		return directories.Result{Code: "more"}
	}
	if got := s.permissionStep(ctx, token, step); got.Code != "more" {
		t.Fatal(got)
	}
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
	s.DirectoryOperation = func(context.Context, directories.Frame) directories.Result {
		t.Fatal("revoked")
		return directories.Result{}
	}
	editor.Action = "openText"
	editor.Version, editor.Draft, editor.Confirmed, editor.Ticket = "", nil, false, ""
	if got, err := call(editor); err != Forbidden || got.Text != nil {
		t.Fatal(err)
	}
	if _, err := call(archive); err != Forbidden {
		t.Fatal(err)
	}
	restore := archive
	restore.Action = "restore"
	restore.Record = strings.Repeat("A", 26)
	restore.Relative = "note"
	restore.Confirmed = true
	restore.Ticket = q.Ticket
	if _, err := call(restore); err != Forbidden {
		t.Fatal(err)
	}
	create.Confirmed, create.Ticket = true, q.Ticket
	if _, err := call(create); err != Forbidden {
		t.Fatal(err)
	}
	if got := s.permissionStep(ctx, token, step); got.Code != "" {
		t.Fatal(got)
	}
	if got, err := call(list); err != nil || len(got.Roots) != 0 {
		t.Fatal(got, err)
	}
	s.DirectoryOperation = func(context.Context, directories.Frame) directories.Result {
		return directories.Result{Code: "ok", Proof: proof, Next: &directories.Permissions{UID: 1001, GID: 1002}}
	}
	if got, err := call(q); err != nil || got.Code != "ok" {
		t.Fatal(got, err)
	}
	if got := s.permissionStep(ctx, token, step); got.Code != "" {
		t.Fatal("reused revision", got)
	}
	if _, err := call(create); err != Forbidden {
		t.Fatal(err)
	}
}

func TestSearchRevocationStopsWork(t *testing.T) {
	for _, reason := range []string{"revoke", "logout", "destination"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := fixture(t)
			s.policy.Mode = "native"
			s.policy.DataDir = "/data/panel"
			token := signedIn(t, s, "test")
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			call := func(q directories.Request) (directories.Result, error) {
				return s.Directories(ctx, token, "loopback", "", "", q)
			}
			proof := strings.Repeat("a", 64)
			s.DirectoryOperation = func(context.Context, directories.Frame) directories.Result {
				return directories.Result{Code: "ok", Proof: proof, Next: &directories.Permissions{UID: 1001, GID: 1002}}
			}
			q := directories.Request{Action: "grant", Path: "/data/docs", User: "owner", Group: "team", Mode: "0750", FileMode: "0640", Confirmed: true, Ticket: strings.Repeat("x", 26)}
			if _, err := call(q); err != nil {
				t.Fatal(err)
			}
			roots, err := call(directories.Request{Action: "roots"})
			if err != nil || len(roots.Roots) != 1 {
				t.Fatal(roots, err)
			}
			revision := roots.Roots[0].Revision
			search := directories.Request{Action: "search", Path: q.Path, Identity: proof, Revision: revision, Filter: &directories.SearchFilter{}, Confirmed: true}
			if reason == "destination" {
				q.Path = "/data/second"
				if _, err := call(q); err != nil {
					t.Fatal(err)
				}
				list, err := call(directories.Request{Action: "roots"})
				if err != nil {
					t.Fatal(err)
				}
				for _, r := range list.Roots {
					if r.Path == q.Path {
						revision = r.Revision
					}
				}
				search = directories.Request{Action: "relocate", Path: search.Path, Revision: search.Revision, Identity: proof, Relative: "source", Destination: "target", DestinationRoot: q.Path, DestinationRevision: revision, Confirmed: true, Ticket: q.Ticket}
				injected := search
				injected.DestinationProof = proof
				if _, err := call(injected); err != Invalid {
					t.Fatal(err)
				}
			}
			want := Forbidden
			if reason == "logout" {
				want = Unauthorized
			}
			stopped := make(chan struct{})
			s.DirectoryOperation = func(work context.Context, f directories.Frame) directories.Result {
				if f.Query.Proof != proof || !f.Valid() {
					t.Error("invalid frame")
				}
				if reason == "logout" {
					if err := s.Logout(ctx, token); err != nil {
						t.Error(err)
					}
				} else if _, err := call(directories.Request{Action: "revoke", Path: q.Path, Revision: revision, Confirmed: true}); err != nil {
					t.Error(err)
				}
				<-work.Done()
				close(stopped)
				return directories.Result{Code: "ok", Entries: []directories.Entry{{Name: "secret"}}}
			}
			if got, err := call(search); err != want || len(got.Entries) != 0 {
				t.Fatal(got, err)
			}
			select {
			case <-stopped:
			case <-ctx.Done():
				t.Fatal("search still active")
			}
		})
	}
}
