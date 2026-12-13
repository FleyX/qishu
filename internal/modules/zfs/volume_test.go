package zfs

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestVolumeChange(t *testing.T) {
	owner := strings.Repeat("a", 64)
	for _, tc := range []struct {
		scenario, want string
		writes         int
	}{
		{"grow", "ok", 1},
		{"create", "ok", 1},
		{"shrink", "size", 0},
		{"equal", "size", 0},
		{"space", "space", 0},
		{"exists", "exists", 0},
		{"expired", "changed", 0},
		{"session", "changed", 0},
		{"target", "changed", 0},
		{"replaced", "identity", 0},
		{"pool", "identity", 0},
		{"parent", "identity", 0},
		{"config", "configChanged", 0},
		{"available", "capacityChanged", 0},
		{"protected", "unsafe", 0},
		{"unverified", "unknown", 1},
		{"wrongGUID", "unknown", 1},
		{"memberBefore", "configChanged", 0},
		{"memberAfter", "unknown", 1},
		{"createMemberAfter", "unknown", 1},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			m := VolumeManager{}
			s := volumeState{pool: "1", parent: "2", volume: "3", config: "a", current: 8 << 20, available: 32 << 20, block: 16384}
			q := VolumeRequest{Action: "grow", Name: "tank/data", MiB: 16}
			switch tc.scenario {
			case "create", "createMemberAfter":
				q.Action = "create"
				s.current = 0
				s.volume = ""
			case "exists":
				q.Action = "create"
			case "shrink":
				q.MiB = 4
			case "equal":
				q.MiB = 8
			case "space":
				q.MiB = 41
			}
			writes := 0
			call := func(id string) VolumeResult {
				return m.change(t.Context(), id, q, func(context.Context, string) (volumeState, bool) { return s, tc.scenario != "protected" }, func(_ context.Context, path string, args ...string) ([]byte, error) {
					writes++
					expected := "set volsize=16777216 tank/data"
					if q.Action == "create" {
						expected = "create -V 16777216 tank/data"
					}
					if path != zfsTool || strings.Join(args, " ") != expected {
						t.Fatal(path, args)
					}
					if tc.scenario != "unverified" {
						s.current = 16 << 20
					}
					s.volume = "3"
					s.config = "updated"
					s.available -= 8 << 20
					if tc.scenario == "memberAfter" || tc.scenario == "createMemberAfter" {
						s.members = "replaced"
					}
					if tc.scenario == "wrongGUID" {
						s.volume = "4"
					}
					return nil, nil
				})
			}
			out := call(owner)
			if writes != 0 {
				t.Fatal("preview wrote")
			}
			if out.Code == "ok" {
				q.Ticket = out.Ticket
				q.Confirmed = true
				id := owner
				switch tc.scenario {
				case "expired":
					g := m.pending[q.Ticket]
					g.until = time.Now()
					m.pending[q.Ticket] = g
				case "session":
					id = strings.Repeat("b", 64)
				case "target":
					q.MiB++
				case "replaced":
					s.volume = "4"
				case "pool":
					s.pool = "5"
				case "parent":
					s.parent = "6"
				case "memberBefore":
					s.members = "replaced"
				case "config":
					s.config = "b"
				case "available":
					s.available--
				}
				out = call(id)
				if call(owner).Code != "changed" {
					t.Fatal("replay")
				}
			}
			if out.Code != tc.want || writes != tc.writes {
				t.Fatal(out, writes)
			}
		})
	}
}

func TestVolumeParse(t *testing.T) {
	parent := "tank\tfilesystem\t1\t10485760\t-\t-\toff\t0\t0\t0\t0\t-\tlz4\tstandard\toff\t-\t1"
	child := "tank/v\tvolume\t2\t10485760\t8388608\t16384\toff\t-\t-\t0\t0\tdefault\tlz4\tstandard\toff\t-\t1"
	if s, ok := parseVolume(parent+"\n"+child, "tank/v", volumeState{}); !ok || s.current != 8<<20 || s.available != 10<<20 {
		t.Fatal(s)
	}
	for _, raw := range []string{child, parent + "\n" + child + "\n" + child, parent + "\n" + strings.Replace(child, "volume", "filesystem", 1), strings.Replace(parent, "off", "on", 1), parent + "\ninvalid"} {
		if _, ok := parseVolume(raw, "tank/v", volumeState{}); ok {
			t.Fatal(raw)
		}
	}
}

func TestVolumePoolBinding(t *testing.T) {
	const raw = "guid\t42\nbootfs\t-\nreadonly\toff\naltroot\t-\n"
	p := Pool{Name: "tank", Scan: &Scan{GUID: "42"}, Nodes: []Node{{Kind: "disk", Position: "data.0.0", Disk: "sdb"}}}
	first, err := bindPool(p, "device", 1, []byte(raw))
	if err != nil || first.statusGUID != "42" {
		t.Fatal(first, err)
	}
	for _, props := range []string{
		strings.Replace(raw, "altroot\t-", "altroot\t/mnt/other", 1),
		strings.Replace(raw, "altroot\t-\n", "", 1),
		strings.Replace(raw, "42", "43", 1),
		strings.Replace(raw, "bootfs\t-", "bootfs\ttank/root", 1),
		raw + "altroot\t-\n",
	} {
		if _, err := bindPool(p, "device", 1, []byte(props)); err == nil {
			t.Fatal("unsafe pool")
		}
	}
	p.Allocated = new(uint64(1024))
	if next, e := bindPool(p, "device", 1, []byte(raw)); e != nil || next != first {
		t.Fatal("allocation changed identity")
	}
	if next, e := bindPool(p, "new-device", 1, []byte(raw)); e != nil || next == first {
		t.Fatal("device change ignored")
	}
	p.Nodes[0].Position = "data.0.1"
	if next, e := bindPool(p, "device", 1, []byte(raw)); e != nil || next == first {
		t.Fatal("topology change ignored")
	}
}
