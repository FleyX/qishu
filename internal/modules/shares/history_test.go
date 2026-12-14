package shares

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func historyFixture(t *testing.T, proto string, changes int) (*Manager, string, string) {
	t.Helper()
	var m *Manager
	var q Request
	path := smbFile
	if proto == "smb" {
		m, q = managedFixture(t)
	} else {
		m, q, _ = exportFixture(t, "")
		path = NFS
	}
	list := m.Apply(t.Context(), owner, Request{Action: proto + "History"})
	if list.Code != "preview" || len(list.Versions) != 0 {
		t.Fatal("initial history", list)
	}
	var first string
	for i := 0; i < changes; i++ {
		var c Request
		if proto == "smb" {
			q.Share.Value.Comment = fmt.Sprintf("edition %d", i)
			q.Share.Revision = preview(t, m).ShareRevision
			c = confirmShare(t, m, q)
			q.Action = "shareUpdate"
		} else {
			q.Export.Version = preview(t, m).ExportRevision
			q.Export.Clients[0].Address = fmt.Sprintf("192.0.2.%d", i+1)
			c = prepareExport(t, m, q)
			q.Action = "exportUpdate"
		}
		if r := m.Apply(t.Context(), owner, c); r.Code != "ok" {
			t.Fatalf("change %d: %s", i, r.Code)
		}
		if i == 0 {
			f, _ := m.read(m.path(path))
			first = f.Data
		}
	}
	return m, m.path(path), first
}

func restorePreview(t *testing.T, m *Manager, proto string) Request {
	t.Helper()
	q := Request{Action: proto + "Restore", Version: "2"}
	r := m.Apply(t.Context(), owner, q)
	if r.Code != "preview" || r.Ticket == "" || r.Before == "" || r.After == "" || r.Before == r.After || strings.Contains(r.Before+r.After, "archive") {
		t.Fatal("invalid diff", r)
	}
	if proto == "smb" && !strings.Contains(r.After, "edition 0") || proto == "nfs" && !strings.Contains(r.After, "192.0.2.1(") {
		t.Fatal("wrong target")
	}
	q.Ticket, q.Confirmed, q.ConfirmTarget = r.Ticket, true, q.Version
	return q
}

func TestHistoryRetentionAndRestore(t *testing.T) {
	for _, proto := range []string{"smb", "nfs"} {
		t.Run(proto, func(t *testing.T) {
			m, path, first := historyFixture(t, proto, 20)
			list := m.Apply(t.Context(), owner, Request{Action: proto + "History"})
			if len(list.Versions) != 19 || list.Versions[0].ID != "20" || list.Versions[18].ID != "2" {
				t.Fatal("retention", list)
			}
			if r := m.Apply(t.Context(), owner, Request{Action: proto + "Restore", Version: "1"}); r.Code != "conflict" {
				t.Fatal("evicted version")
			}
			preserved := m.path("/srv/data/.zfs/snapshot/day/sample")
			writeFixture(t, preserved, "keep")
			q := restorePreview(t, m, proto)
			if r := m.Apply(t.Context(), owner, q); r.Code != "ok" || proto == "nfs" && (len(r.Checks) != 2 || r.Checks[0].State != "applied") {
				t.Fatal(r)
			}
			if f, err := m.read(path); err != nil || f.Data != first {
				t.Fatal("not restored")
			}
			if b, _ := os.ReadFile(preserved); string(b) != "keep" {
				t.Fatal("data changed")
			}
			if r := m.Apply(t.Context(), owner, q); r.Code != "conflict" {
				t.Fatal("replay")
			}
			list = m.Apply(t.Context(), owner, Request{Action: proto + "History"})
			if len(list.Versions) != 19 || list.Versions[0].ID != "21" || list.Versions[18].ID != "3" {
				t.Fatal("restore must archive previous")
			}
		})
	}
}

func TestHistoryConflictAndRecovery(t *testing.T) {
	for _, proto := range []string{"smb", "nfs"} {
		for _, fault := range []string{"target", "session", "expired", "private", "directory", "history", "manual", "reload", "external", "recovery"} {
			t.Run(proto+"/"+fault, func(t *testing.T) {
				m, path, _ := historyFixture(t, proto, 2)
				q := restorePreview(t, m, proto)
				before, _ := m.read(path)
				actor := owner
				want, content := "conflict", before.Data
				switch fault {
				case "target":
					q.Version, q.ConfirmTarget = "1", "1"
				case "session":
					actor = strings.Repeat("b", 64)
				case "expired":
					g := m.grants[q.Ticket]
					g.expires = time.Now()
					m.grants[q.Ticket] = g
				case "private":
					q.Private = "/srv"
				case "directory":
					m.ExportProof = func(context.Context, string) (string, error) { return "other", nil }
				case "history":
					a, _ := m.history(path)
					writeFixture(t, filepath.Join(a.dir, a.entries[1].name), marker)
				case "manual":
					content = "# external\n"
					writeFixture(t, path, content)
				case "reload", "external", "recovery":
					want = "unknown"
					if fault == "reload" {
						want = "restored"
					}
					if fault == "external" {
						content = "# edited during reload\n"
					}
				}
				run := m.run
				reloads := 0
				m.run = func(ctx context.Context, name string, args ...string) (string, error) {
					if name == "smbcontrol" && args[1] == "reload-config" || name == "exportfs" && args[0] == "-ra" {
						reloads++
						if fault == "external" {
							writeFixture(t, path, content)
						}
						if reloads == 1 || fault == "recovery" {
							return "", os.ErrPermission
						}
					}
					return run(ctx, name, args...)
				}
				r := m.Apply(t.Context(), actor, q)
				if r.Code != want {
					t.Fatalf("got %s want %s", r.Code, want)
				}
				if b, _ := os.ReadFile(path); string(b) != content {
					t.Fatal("overwritten")
				}
				if want == "conflict" && reloads != 0 || want == "restored" && reloads != 2 || fault == "external" && reloads != 1 {
					t.Fatal("reloads", reloads)
				}
				if want == "unknown" {
					if _, e := os.Stat(path + ".previous"); e != nil {
						t.Fatal("missing evidence")
					}
					state := "previous"
					if fault == "external" {
						state = "unknown"
					}
					if proto == "nfs" && (len(r.Checks) == 0 || r.Checks[0].State != state) {
						t.Fatal("lost live result", r)
					}
					if proto == "smb" && fault == "recovery" && r.ConfigState != "previous" {
						t.Fatal("missing disk result")
					}
				}
			})
		}
	}
}

func TestRestoreBindsAllShadowTargets(t *testing.T) {
	for _, fault := range []string{"format", "missing", "confirm", "before", "after", "ok"} {
		t.Run(fault, func(t *testing.T) {
			m, q := managedFixture(t)
			const family = "auto-0123456789abcdef"
			m.shadowProbe = func(_ context.Context, s Share) (ShadowCheck, string) {
				return ShadowCheck{State: "ready", Count: 1, Format: s.Shadow}, s.Name
			}
			change := func() {
				t.Helper()
				q.Share.Revision = preview(t, m).ShareRevision
				if r := m.Apply(t.Context(), owner, confirmShare(t, m, q)); r.Code != "ok" {
					t.Fatal(q.Action, r.Code)
				}
			}
			q.Share.Value.Shadow = "utc"
			change()
			q.Share.Value.Name = "music"
			q.Share.Value.Shadow = family
			change()
			q.Action = "shareUpdate"
			q.Share.Value.Shadow = ""
			change()
			restore := Request{Action: "smbRestore", Version: "3"}
			original := m.shadowProbe
			seen := map[string]int{}
			m.shadowProbe = func(ctx context.Context, s Share) (ShadowCheck, string) {
				seen[s.Name]++
				report, evidence := original(ctx, s)
				if s.Name == "books" {
					switch fault {
					case "format":
						report.Format = family
					case "missing":
						report = ShadowCheck{State: "empty"}
					case "confirm", "before", "after":
						step := map[string]int{"confirm": 2, "before": 3, "after": 4}[fault]
						if seen[s.Name] >= step {
							evidence = "replaced"
						}
					}
				}
				return report, evidence
			}
			r := m.Apply(t.Context(), owner, restore)
			if fault == "format" || fault == "missing" {
				if r.Code != "conflict" || r.Ticket != "" {
					t.Fatal("unsafe target accepted")
				}
				return
			}
			if r.Code != "preview" || r.Ticket == "" || !strings.Contains(r.After, "shadow:format = "+family) || seen["books"] != 1 || seen["music"] != 1 {
				t.Fatal("incomplete preview", r, seen)
			}
			restore.Confirmed, restore.Ticket, restore.ConfirmTarget = true, r.Ticket, restore.Version
			got := m.Apply(t.Context(), owner, restore)
			state := preview(t, m)
			switch fault {
			case "ok":
				if got.Code != "ok" || state.Shares[1].Shadow != family || seen["books"] < 5 || seen["music"] < 5 {
					t.Fatal(got, seen)
				}
			case "after":
				if got.Code != "unknown" || got.ConfigState != "applied" {
					t.Fatal(got)
				}
				if _, e := os.Stat(m.path(smbFile + ".previous")); e != nil {
					t.Fatal(e)
				}
			default:
				if got.Code != "conflict" || state.Shares[1].Shadow != "" {
					t.Fatal("changed after stale confirmation", got)
				}
			}
		})
	}
}

func TestShadowDetectionCannotConfirmExplicitFormat(t *testing.T) {
	m, q := managedFixture(t)
	m.shadowProbe = func(context.Context, Share) (ShadowCheck, string) {
		return ShadowCheck{State: "ready", Format: "utc", Count: 1}, "proof"
	}
	for _, action := range []string{"shareCreate", "shareUpdate"} {
		q.Action = action
		q.Share.Revision = preview(t, m).ShareRevision
		q.Share.Value.Shadow = "detect"
		c := confirmShare(t, m, q)
		c.Share.Value.Shadow = "utc"
		if got := m.Apply(t.Context(), owner, c); got.Code != "conflict" {
			t.Fatal("changed request accepted", action, got.Code)
		}
		q.Share.Value.Shadow = ""
		if got := m.Apply(t.Context(), owner, confirmShare(t, m, q)); got.Code != "ok" {
			t.Fatal(got.Code)
		}
	}
}
