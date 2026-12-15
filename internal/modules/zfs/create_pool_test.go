package zfs

import (
	"context"
	"fmt"
	"qishu/internal/modules/disks"
	"strings"
	"testing"
	"time"
)

func TestPoolPlans(t *testing.T) {
	for _, tc := range []struct {
		k       string
		n, loss int
	}{{"single", 1, 0}, {"stripe", 2, 0}, {"mirror", 3, 2}, {"raidz1", 3, 1}, {"raidz2", 4, 2}, {"raidz3", 5, 3}} {
		t.Run(tc.k, func(t *testing.T) {
			q := PoolCreation{Name: "tank", AllowWake: true}
			c := map[string]poolCandidate{}
			add := func(k string, n int) {
				g := PoolGroup{Kind: k}
				for i := 0; i < n; i++ {
					name := fmt.Sprintf("sd%c", 'a'+len(c))
					g.Members = append(g.Members, PoolDisk{name, fingerprint(name)})
					c[name] = poolCandidate{disks.Disk{Capacity: new(uint64(100 + i))}, "/dev/disk/by-id/" + name, "proof"}
				}
				q.Groups = append(q.Groups, g)
			}
			add(tc.k, tc.n)
			count := 1
			if tc.loss > 0 {
				add(tc.k, tc.n)
				count++
			}
			add("log", 1)
			add("spare", 1)
			add("cache", 1)
			args, r := q.plan(c)
			if !q.Valid() || r.Capacity != uint64(count*(tc.n-tc.loss)*100) || r.Tolerance != tc.loss || strings.Contains(strings.Join(args, " "), "-f") {
				t.Fatal(args, r)
			}
			c["sda"] = poolCandidate{c["sda"].Disk, c["sda"].Path, "changed"}
			if _, after := q.plan(c); after.Ticket == r.Ticket {
				t.Fatal("stale proof")
			}
			q.Groups[len(q.Groups)-1].Members[0] = q.Groups[0].Members[0]
			if q.Valid() {
				t.Fatal("duplicate")
			}
		})
	}
}
func TestPoolRestrictions(t *testing.T) {
	q := PoolCreation{Name: "tank", Groups: []PoolGroup{{"single", []PoolDisk{{"sda", fingerprint("sda")}}}}}
	if q.Valid() {
		t.Fatal("wake")
	}
	q.AllowWake = true
	for _, k := range []string{"mirror", "stripe", "raidz1", "raidz2", "raidz3", "spare", "log", "cache", "-f"} {
		q.Groups[0].Kind = k
		if q.Valid() {
			t.Fatal(k)
		}
	}
	q.Groups[0].Kind = "single"
	for _, name := range []string{"-f", "mirror", "tank/home", "tank;id", "raidz2"} {
		q.Name = name
		if q.Valid() {
			t.Fatal(name)
		}
	}
}
func TestPoolMemberEvidence(t *testing.T) {
	raw := `{"pools":{"tank":{"name":"tank","state":"ONLINE","pool_guid":"1","vdevs":{"tank":{"name":"tank","state":"ONLINE","guid":"1","vdev_type":"root","vdevs":{"a":{"name":"wwn-a","guid":"2","state":"ONLINE","vdev_type":"disk","path":"/dev/disk/by-id/wwn-a-part1","devid":"wwn-a-part1"}}}}}}}`
	q := PoolCreation{Name: "tank", Groups: []PoolGroup{{"single", []PoolDisk{{"sda", fingerprint("sda")}}}}}
	c := map[string]poolCandidate{"sda": {Path: "/dev/disk/by-id/wwn-a"}}
	matches := func(raw string) bool {
		return q.matches(createdPool([]byte(raw)), c, func(s string) string {
			if s == "wwn-a-part1" {
				return "sda"
			}
			return ""
		})
	}
	if !matches(raw) {
		t.Fatal("valid evidence")
	}
	for _, s := range []string{"{}", strings.ReplaceAll(raw, "ONLINE", "OFFLINE"), strings.ReplaceAll(raw, "wwn-a", "wwn-b"), strings.ReplaceAll(raw, "tank", "other"), strings.Replace(raw, `"2"`, `"1"`, 1)} {
		if matches(s) {
			t.Fatal("wrong member")
		}
	}
}

func TestPoolWriteAllowed(t *testing.T) {
	for _, test := range []string{"active", "moved", "cancelled", "denied", "disconnected"} {
		t.Run(test, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			approved := false
			approve := func(context.Context) func() bool {
				if test == "denied" {
					return nil
				}
				approved = true
				return func() bool { return test != "disconnected" }
			}
			paths := 0
			same := func(_ disks.Disk, path string) bool {
				if !approved {
					t.Fatal("path checked before approval")
				}
				paths++
				if test == "cancelled" {
					cancel()
				}
				return test != "moved" || path != "first"
			}
			allowed := poolWriteAllowed(ctx, map[string]poolCandidate{"a": {Path: "first"}, "b": {Path: "second"}}, approve, same)
			if allowed != (test == "active") || allowed && paths != 2 {
				t.Fatal(allowed, paths)
			}
		})
	}
}
