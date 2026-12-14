package shares

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func managedFixture(t *testing.T) (*Manager, Request) {
	t.Helper()
	m := fixture(t)
	if commit(t, m, preview(t, m).Ticket) != "ok" {
		t.Fatal("setup")
	}
	m.ExportProof = func(_ context.Context, path string) (string, error) { return path, nil }
	m.IdentityProof = func(names []string) (string, error) { return strings.Join(names, " "), nil }
	run := m.run
	m.run = func(ctx context.Context, name string, args ...string) (string, error) {
		path := m.path(smbFile)
		if name == "testparm" && args[0] == "-sv" {
			if strings.HasSuffix(args[1], ".check") {
				path += ".previous"
			}
			data, e := os.ReadFile(path)
			return "[global]\nvfs objects =\nroot preexec =\nroot postexec =\npreexec =\npostexec =\ninherit owner = no\ninherit acls = No\nwide links = No\nprintable = No\navailable = Yes\n" + string(data), e
		}
		if name == "smbclient" && strings.HasPrefix(args[0], "//") {
			data, _ := os.ReadFile(path)
			if string(data) == marker {
				return "absent", nil
			}
			return "denied", nil
		}
		return run(ctx, name, args...)
	}
	s := Share{Name: "books", Path: "/srv/books", CreateMask: "0640", DirectoryMask: "0750", Readers: "alice", Writers: "+team"}
	return m, Request{Action: "shareCreate", Share: &ShareChange{Revision: preview(t, m).ShareRevision, Value: s}}
}
func confirmShare(t *testing.T, m *Manager, q Request) Request {
	t.Helper()
	r := m.Apply(t.Context(), owner, q)
	if r.Code != "preview" || r.Ticket == "" {
		t.Fatal("preview", r.Code)
	}
	q.Confirmed = true
	q.Ticket = r.Ticket
	q.ConfirmTarget = q.Share.Value.Name
	return q
}
func TestSMBReferences(t *testing.T) {
	m, q := managedFixture(t)
	apply := func() {
		t.Helper()
		c := confirmShare(t, m, q)
		if r := m.Apply(t.Context(), owner, c); r.Code != "ok" {
			t.Fatal(r.Code)
		}
		if r := m.Apply(t.Context(), owner, c); r.Code != "conflict" {
			t.Fatal("replay")
		}
		q.Share.Revision = preview(t, m).ShareRevision
	}
	check := func(alice, team bool) {
		refs := m.References(t.Context())
		if !refs.Complete || slices.Contains(refs.Users, "alice") != alice || slices.Contains(refs.Groups, "team") != team {
			t.Fatal(refs)
		}
	}
	apply()
	check(true, true)
	q.Action = "shareUpdate"
	q.Share.Value.Readers = ""
	apply()
	check(false, true)
	q.Action = "shareDelete"
	apply()
	check(false, false)
	if b, _ := os.ReadFile(m.path(smbFile)); string(b) != marker {
		t.Fatal("retained deleted share")
	}
}
func TestSMBChangeBoundaries(t *testing.T) {
	for _, kind := range []string{"main", "directory", "identity", "draft", "owner", "unsafe", "candidate", "reload", "verify", "external", "recovery"} {
		t.Run(kind, func(t *testing.T) {
			m, q := managedFixture(t)
			q = confirmShare(t, m, q)
			run := m.run
			want := "conflict"
			expected := marker
			actor := owner
			path := m.path(smbFile)
			switch kind {
			case "main":
				writeFixture(t, m.path(SMB), example+"# edit\n"+include)
			case "directory":
				m.ExportProof = func(context.Context, string) (string, error) { return "changed", nil }
			case "identity":
				m.IdentityProof = func([]string) (string, error) { return "changed", nil }
			case "draft":
				q.Share.Value.Writers = "bob"
			case "owner":
				actor = strings.Repeat("e", 64)
			case "unsafe":
				q.Share.Value.Path = "/data\n[global]"
				want = "invalid"
			case "candidate":
				want = "invalid"
			case "reload", "verify":
				want = "restored"
			case "external":
				want = "unknown"
				expected = "# manual\n"
			case "recovery":
				want = "unknown"
			}
			reloads := 0
			m.run = func(ctx context.Context, name string, args ...string) (string, error) {
				if name == "smbcontrol" && args[1] == "reload-config" {
					reloads++
					if kind == "external" {
						writeFixture(t, path, expected)
						return "", errors.New("changed")
					}
					if kind == "reload" && reloads == 1 || kind == "recovery" {
						return "", errors.New("failed")
					}
				}
				got, err := run(ctx, name, args...)
				if name == "testparm" && args[0] == "-sv" && (kind == "candidate" || kind == "verify" && reloads == 1) {
					got = strings.Replace(got, "write list = +team", "write list = alice", 1)
				}
				return got, err
			}
			if r := m.Apply(t.Context(), actor, q); r.Code != want {
				t.Fatalf("%s want %s", r.Code, want)
			}
			if b, _ := os.ReadFile(path); string(b) != expected {
				t.Fatal("unexpected config")
			}
			if want == "restored" && reloads != 2 || kind == "candidate" && reloads != 0 {
				t.Fatal("reload count", reloads)
			}
			if kind == "external" && preview(t, m).SMB.State != "conflict" {
				t.Fatal("adopted external edit")
			}
		})
	}
}

func TestShareConfirmationBindsExport(t *testing.T) {
	m, q := managedFixture(t)
	current := "/srv/books 192.0.2.2(ro,sync,root_squash,subtree_check)\n"
	writeFixture(t, m.path("/etc/exports"), current)
	c := confirmShare(t, m, q)
	writeFixture(t, m.path("/etc/exports"), strings.Replace(current, "(ro,", "(rw,", 1))
	if r := m.Apply(t.Context(), owner, c); r.Code != "conflict" {
		t.Fatal("published after NFS authorization changed")
	}
	if b, err := os.ReadFile(m.path(smbFile)); err != nil || string(b) != marker {
		t.Fatal("changed SMB configuration")
	}
}
