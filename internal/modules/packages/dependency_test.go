package packages

import (
	"encoding/json/v2"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDependencyScope(t *testing.T) {
	for feature, name := range dependencyPackages {
		q := Request{"install", []string{feature}}
		row := Row{Name: name + ":amd64", Target: "1", Kind: "regular"}
		report := Report{Changes: []Row{row}}
		if !q.Valid() || report.Target(q) != row.Name+"=1" {
			t.Fatal(q)
		}
		for _, bad := range []Row{{Name: "other:amd64", Kind: "regular", Target: "2", Current: "1"}, {Name: "other:amd64", Target: "1", Kind: "unknown"}, {Name: "other:amd64", Target: "1", Kind: "regular", Held: true}} {
			report.Changes = []Row{row, bad}
			if report.Target(q) != "" {
				t.Fatal(bad)
			}
		}
		f := Frame{Owner: strings.Repeat("0", 64), Digest: strings.Repeat("1", 64), Action: "prepare", Query: q, Target: "other:amd64=1"}
		if f.Valid() {
			t.Fatal(f)
		}
	}
	for _, names := range [][]string{{"samba"}, {"smb", "invalid"}, {"timers"}, {"apt:amd64"}} {
		if (Request{"install", names}).Valid() {
			t.Fatal(names)
		}
	}
}

// 仅在一次性来宾内用合成源，先普通账户预览，再由 root 执行。
func TestDisposableDependency(t *testing.T) {
	feature := os.Getenv("QISHU_DISPOSABLE_DEPENDENCY")
	if feature == "" {
		t.Skip("需要受控源")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Fatal(err)
	}
	q := Request{"install", strings.Split(feature, ",")}
	if os.Geteuid() != 0 {
		report, err := Preview(t.Context(), q)
		if want := os.Getenv("DENY"); want != "" {
			if pair := os.Getenv("CONFLICT"); pair != "" && strings.Join(report.Conflicts, ",") != pair {
				t.Fatal(report.Conflicts)
			}
			if err == nil || InstallReason(err) != want {
				t.Fatal("expected", want, "got", InstallReason(err))
			}
			return
		}
		if err != nil || report.Target(q) == "" {
			t.Fatal(report, err)
		}
		b, err := json.Marshal(report)
		if err != nil || os.WriteFile("/tmp/preview.json", b, 0644) != nil {
			t.Fatal("preview")
		}
		return
	}
	var report Report
	b, err := os.ReadFile("/tmp/preview.json")
	if err != nil || json.Unmarshal(b, &report) != nil {
		t.Fatal("fixture")
	}
	f := Frame{Action: "prepare", Owner: strings.Repeat("a", 64), Query: q, Digest: report.Digest, Target: report.Target(q)}
	var m Manager
	f.Ticket = m.Apply(t.Context(), f).Ticket
	f.Action = "upgrade"
	r := m.Apply(t.Context(), f)
	for r.Code == "running" {
		time.Sleep(time.Millisecond * 100)
		r = m.Apply(t.Context(), Frame{Action: "status", Owner: f.Owner})
	}
	t.Log(r)
	if r.Feature != q.Feature() || r.Code != os.Getenv("EXPECT") || m.Apply(t.Context(), f).Code != "unavailable" {
		t.Fatal(r)
	}
}

func TestBatchScope(t *testing.T) {
	q := Request{"install", []string{"smart", "smb", "smart"}}
	if q.Feature() != "smart,smb" {
		t.Fatal(q)
	}
	r := Report{Changes: []Row{{Name: "samba:amd64", Kind: "regular", Target: "1"}, {Name: "common:amd64", Kind: "security", Target: "2"}}}
	f := Frame{Owner: strings.Repeat("a", 64), Digest: strings.Repeat("b", 64), Query: q, Action: "prepare", Target: "samba:amd64=1,common:amd64=2"}
	if f.Valid() || r.Target(q) != "" {
		t.Fatal("partial selection")
	}
	r.Changes = append(r.Changes, Row{Name: "smartmontools:amd64", Kind: "regular", Target: "3"})
	f.Target = r.Target(q)
	if !f.Valid() || f.Target != "samba:amd64=1,common:amd64=2,smartmontools:amd64=3" {
		t.Fatal(f)
	}
	for _, row := range []Row{{Name: "existing:amd64", Current: "1", Target: "1", Kind: "regular"}, {Name: "existing:amd64", Current: "1", Kind: "regular"}, {Name: "existing:amd64", Current: "2", Target: "1", Downgrade: true, Kind: "regular"}} {
		if (Report{Changes: append(r.Changes, row)}).Target(q) != "" {
			t.Fatal(row)
		}
	}
}
