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
	for _, names := range [][]string{{"samba"}, {"smb", "zfs"}, {"timers"}, {"apt:amd64"}} {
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
	q := Request{"install", []string{feature}}
	if os.Geteuid() != 0 {
		report, err := Preview(t.Context(), q)
		if want := os.Getenv("DENY"); want != "" {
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
	if r.Feature != feature || r.Code != os.Getenv("EXPECT") || m.Apply(t.Context(), f).Code != "unavailable" {
		t.Fatal(r)
	}
}
