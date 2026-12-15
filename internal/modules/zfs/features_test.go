package zfs

import (
	"qishu/internal/modules/disks"
	"strings"
	"testing"
)

func TestFeatureEvidence(t *testing.T) {
	const before = "version\t-\nguid\t9\ncompatibility\toff\nfeature@a\tactive\nfeature@b\tenabled\nfeature@c\tdisabled"
	f := parseFeatures(before)
	if f == nil || !f.Eligible || len(f.States) != 3 {
		t.Fatal(f)
	}
	for _, raw := range []string{"", before + "\nguid\t9", before + "\nfeature@b\tactive", before + "\nfeature@bad path\tenabled", before + "\nfeature@d\tunknown", "guid\t9\ncompatibility\toff", strings.Replace(before, "9", "0", 1)} {
		if parseFeatures(raw) != nil {
			t.Fatal(raw)
		}
	}
	for _, raw := range []string{strings.Replace(before, "off", "legacy", 1), strings.Replace(before, "off", "custom", 1), before + "\nunsupported@org.test:rare\tinactive"} {
		if p := parseFeatures(raw); p == nil || p.Eligible {
			t.Fatal(p)
		}
	}
	after := strings.Replace(before, "disabled", "enabled", 1)
	for _, version := range []string{"", "version\t28\n", "version\t5000\n", "version\t?\n"} {
		if parseFeatures(strings.Replace(before, "version\t-\n", version, 1)) != nil || f.upgraded(parseFeatures(strings.Replace(after, "version\t-\n", version, 1))) {
			t.Fatal(version)
		}
	}
	if !f.upgraded(parseFeatures(after)) || !f.upgraded(parseFeatures(strings.Replace(before, "disabled", "active", 1))) {
		t.Fatal("complete")
	}
	for _, raw := range []string{"", before, strings.Replace(after, "9", "8", 1), strings.Replace(after, "active", "enabled", 1), strings.Replace(after, "off", "legacy", 1), after + "\nfeature@new\tenabled", strings.Replace(after, "@c", "@d", 1)} {
		if f.upgraded(parseFeatures(raw)) {
			t.Fatal(raw)
		}
	}
}
func TestFeatureIntent(t *testing.T) {
	q := PoolCreation{Name: "demo", Groups: []PoolGroup{{"single", []PoolDisk{{"sda", fingerprint("sda")}}}}, AllowWake: true}
	c := map[string]poolCandidate{"sda": {Disk: disks.Disk{Capacity: new(uint64(100))}, Path: "/dev/disk/by-id/test"}}
	last := ""
	for _, name := range []string{"off", "legacy"} {
		q.Compatibility = name
		args, r := q.plan(c)
		if !q.Valid() || r.Ticket == last || strings.Join(args, " ") != "-o compatibility="+name+" -m none demo /dev/disk/by-id/test" {
			t.Fatal(args, r)
		}
		last = r.Ticket
	}
	for _, name := range []string{"legacy,off", "/etc/test", "-f"} {
		q.Compatibility = name
		if q.Valid() {
			t.Fatal(name)
		}
	}
	read := Transfer{Name: "demo", Mode: "features", AllowWake: true}
	if !read.Valid() {
		t.Fatal(read)
	}
	read.Confirmed = true
	if read.Valid() {
		t.Fatal("writable scan")
	}
	read.Confirmed = false
	read.AllowWake = false
	if read.Valid() {
		t.Fatal("wake")
	}
}

func TestExpansionRejectsCompatibility(t *testing.T) {
	for _, mode := range []string{"inspect", "check", "add", "convert", "extend", "replace", "widen"} {
		q := PoolCreation{Name: "tank", AllowWake: true, Mode: mode, PoolID: "12"}
		switch mode {
		case "inspect":
			q.PoolID = ""
		case "check":
			q.Check = fingerprint("layout") + ".-1.120." + fingerprint(0)
		default:
			q.Groups = []PoolGroup{{"single", []PoolDisk{{"sda", fingerprint("new")}}}}
			if mode != "add" {
				q.Vdev = "20"
			}
		}
		if !q.Valid() {
			t.Fatal(mode)
		}
		for _, profile := range []string{"off", "legacy"} {
			q.Compatibility = profile
			if q.Valid() || q.expansionPlan(nil, nil) != nil {
				t.Fatal(mode, profile)
			}
		}
	}
}
