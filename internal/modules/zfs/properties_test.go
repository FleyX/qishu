package zfs

import (
	"errors"
	"strings"
	"testing"
)

func sampleTree() treeState {
	s := treeState{"pool", map[string]resource{}}
	for _, n := range []string{"tank", "tank/a", "tank/a/b", "tank/a/b/c", "tank/a/d", "tank/a/d/e", "tank/aa"} {
		d := resource{GUID: n, Limit: "none", Kind: "filesystem", Canmount: "on", Mounted: "no", ShareNFS: "off", ShareSMB: "off", Encryption: "off", Used: 512, Available: 2048, Props: map[string]Property{}}
		for k, v := range map[string]string{"compression": "off", "sync": "always", "atime": "on", "readonly": "off", "mountpoint": "none", "quota": "0", "reservation": "0", "recordsize": "131072"} {
			p := Property{k, v, "default", ""}
			if k == "compression" {
				switch n {
				case "tank":
					p.Value = "lz4"
					p.Source = "local"
				case "tank/a", "tank/a/d":
					p.Source = "local"
				case "tank/a/d/e":
					p.Source = "inherited"
					p.From = "tank/a/d"
				case "tank/aa":
					p.Source = "inherited"
					p.From = "tank"
					p.Value = "lz4"
				default:
					p.Source = "inherited"
					p.From = "tank/a"
				}
			}
			d.Props[k] = p
		}
		s.Tree[n] = d
	}
	return s
}

func TestPropertyBoundary(t *testing.T) {
	q := Change{Action: "edit", Name: "tank/a", Values: map[string]string{"compression": "inherit"}}
	s := sampleTree()
	r := q.plan(s)
	if !q.Valid() || r.Code != "preview" || len(r.Changes) != 3 {
		t.Fatal(r)
	}
	for _, i := range r.Changes {
		if i.After.From != "tank" || i.After.Value != "lz4" {
			t.Fatal(i)
		}
	}
	for k, v := range map[string]string{"quota": "inherit", "reservation": "-1", "mountpoint": "/srv/../etc", "recordsize": "513", "sync": "OFF", "compression": "-r", "exec": "on", "readonly": "true", "atime": "off;id"} {
		if validValue(k, v) {
			t.Fatal(k)
		}
	}
	for _, n := range []string{"tank", "-a/b", "tank/..", "tank/a@b", "tank/a#b", "tank//a"} {
		q.Name = n
		if q.Valid() {
			t.Fatal(n)
		}
	}
	q.Name = "tank/a"
	for k, v := range map[string]string{"quota": "511", "reservation": "2561"} {
		q.Values = map[string]string{k: v}
		if q.plan(s).Code != "capacity" {
			t.Fatal(k)
		}
	}
	q.Values = map[string]string{"sync": "disabled"}
	if !q.plan(s).Risk {
		t.Fatal("risk")
	}
	q.Action = "create"
	if q.plan(s).Code != "conflict" {
		t.Fatal("existing")
	}
	q.Name = "tank/new"
	if r := q.plan(s); len(r.Changes) != 8 || !r.Risk {
		t.Fatal(r)
	}
	d := s.Tree["tank"]
	d.ShareNFS = "on"
	s.Tree["tank"] = d
	if q.plan(s).Code != "unsafe" {
		t.Fatal("shared")
	}
}
func TestPreviewBindingAndReadback(t *testing.T) {
	owner := strings.Repeat("f", 64)
	for _, scenario := range []string{"parent", "guid", "session", "descendant", "mount", "partial", "lost", "ok", "replaced", "failed"} {
		t.Run(scenario, func(t *testing.T) {
			s := sampleTree()
			wrote := false
			q := Change{Action: "edit", Name: "tank/a", Values: map[string]string{"compression": "gzip", "sync": "disabled"}}
			read := func() (treeState, error) {
				if wrote && scenario == "lost" {
					return treeState{}, errors.New("lost")
				}
				return s, nil
			}
			check := func(treeState, Report) string {
				if q.Confirmed && scenario == "mount" {
					return ""
				}
				return "dir"
			}
			apply := func(args []string) error {
				if wrote || !q.Confirmed || strings.Join(args, " ") != "set compression=gzip sync=disabled tank/a" {
					t.Fatal(args)
				}
				wrote = true
				if scenario == "failed" {
					return errors.New("failed")
				}
				for _, i := range q.plan(s).Changes {
					if scenario == "partial" && i.After.Name == "sync" {
						continue
					}
					s.Tree[i.Name].Props[i.After.Name] = i.After
				}
				if scenario == "replaced" {
					s.Identity = "other"
				}
				return nil
			}
			r := q.run(t.Context(), owner, read, check, apply)
			if r.Code != "preview" || wrote {
				t.Fatal(r)
			}
			q.Confirmed = true
			q.Version = r.Version
			want := "changed"
			write := false
			switch scenario {
			case "parent":
				s.Tree["tank"].Props["compression"] = Property{"compression", "gzip", "local", ""}
			case "guid":
				d := s.Tree[q.Name]
				d.GUID = "2"
				s.Tree[q.Name] = d
			case "session":
				owner = strings.Repeat("a", 64)
			case "descendant":
				delete(s.Tree, "tank/a/b/c")
			case "mount":
				want = "mount"
			default:
				write = true
				want = scenario
				if scenario == "lost" || scenario == "replaced" {
					want = "unknown"
				}
			}
			out := q.run(t.Context(), owner, read, check, apply)
			if out.Code != want || wrote != write {
				t.Fatal(out.Code, wrote)
			}
		})
	}
}

func TestClearSpaceLimits(t *testing.T) {
	s := sampleTree()
	values := map[string]string{"quota": "0", "reservation": "0"}
	for key := range values {
		s.Tree["tank/a"].Props[key] = Property{key, "2048", "local", ""}
	}
	// OpenZFS 2.3.9 的显式 none 与省略均回读为 0，来源不同。
	for _, tc := range []struct {
		q            Change
		args, source string
	}{
		{Change{Action: "edit", Name: "tank/a", Values: values}, "set quota=none reservation=none tank/a", "local"},
		{Change{Action: "create", Name: "tank/b", Values: values}, "create -u -o quota=none -o reservation=none tank/b", "local"},
		{Change{Action: "create", Name: "tank/b", Values: map[string]string{}}, "create -u tank/b", "default"},
	} {
		if got := strings.Join(tc.q.args(), " "); got != tc.args {
			t.Fatal(got)
		}
		r := tc.q.plan(s)
		count := 0
		for _, i := range r.Changes {
			if _, ok := values[i.After.Name]; !ok {
				continue
			}
			count++
			if i.After.Value != "0" || i.After.Source != tc.source || tc.q.Action == "edit" && (i.Before == nil || i.Before.Value != "2048") {
				t.Fatal(i)
			}
		}
		if r.Code != "preview" || count != 2 {
			t.Fatal(r)
		}
	}
}
