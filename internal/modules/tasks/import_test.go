package tasks

import (
	"context"
	"strings"
	"testing"
)

func TestImportCompatibility(t *testing.T) {
	const timer = "[Timer]\nOnCalendar=daily\nAccuracySec=1s\n[Install]\nWantedBy=timers.target\n"
	const service = "[Service]\nType=oneshot\nNoNewPrivileges=yes\nExecStart=/bin/sh /opt/demo.sh\n"
	users := map[string]string{"root": "0:0", "demo": "1000:1001"}
	for _, tc := range []struct{ timer, service, user, reason string }{
		{timer, service, "root", ""},
		{timer, service + "User=demo\nGroup=1001", "demo", ""},
		{timer, service + "User=1000", "demo", ""},
		{timer, service + "User=qishu", "", "identity"},
		{timer, service + "User=demo\nGroup=0", "", "identity"},
		{timer, service + "Environment=A=1", "", "command"},
		{timer, service + "ExecStart=/bin/false", "", "command"},
		{timer, service + "ExecStartPost=/bin/true", "", "command"},
		{timer, strings.Replace(service, "demo.sh", "../demo.sh", 1), "", "command"},
		{timer, strings.Replace(service, "demo.sh", "demo.sh arg", 1), "", "command"},
		{timer, strings.Replace(service, "yes", "no", 1), "", "command"},
		{timer + "[Timer]\nOnCalendar=hourly", service, "", "schedule"},
		{timer + "[Timer]\nPersistent=yes", service, "", "schedule"},
		{timer + "[Unit]\nAfter=demo.service", service, "", "schedule"},
	} {
		d, reason := parseSource(tc.timer, tc.service, users)
		if reason != tc.reason || d.User != tc.user {
			t.Fatalf("%+v got %+v %s", tc, d, reason)
		}
	}
}

func TestImportBoundaries(t *testing.T) {
	for _, n := range []string{"../a.timer", "qishu-test.timer", "x.service", "--bad.timer", "a@.timer"} {
		if importName(n) != "" {
			t.Fatal(n)
		}
	}
	d := Draft{Source: "backup.timer", Name: importName("backup.timer"), User: "root"}
	if !ValidName.MatchString(d.Name) {
		t.Fatal(d)
	}
	q := Request{Action: "import", Draft: d, Confirmed: true}
	if authorized(q, d) {
		t.Fatal("missing confirmation")
	}
	q.AuthorizedTarget = "qishu-other.timer"
	if authorized(q, d) {
		t.Fatal("wrong target")
	}
	q.AuthorizedTarget = d.Name
	if !authorized(q, d) {
		t.Fatal("confirmed target")
	}
	q.Draft.Script = "injected"
	if Edit(t.Context(), q).Code != "invalid" {
		t.Fatal("accepted caller script")
	}
	d.Source = ""
	if strings.Contains(d.render("0:0")[units+d.Name], "source") {
		t.Fatal("legacy metadata changed")
	}
}

func TestImportRecovery(t *testing.T) {
	stages := []string{"stopOld", "disableOld", "enableNew", "startNew", "verify"}
	recovery := []string{"stopNew", "restoreLink", "restoreOld", "verifyBoth"}
	for fail := 0; fail <= len(stages); fail++ {
		for interrupt := 0; interrupt <= len(recovery); interrupt++ {
			ctx, cancel := context.WithCancel(t.Context())
			var steps, rollback []phase
			calls := 0
			for i, name := range stages {
				steps = append(steps, phase{name, func(context.Context) bool {
					if i == fail {
						cancel()
						return false
					}
					return true
				}})
			}
			for i, name := range recovery {
				rollback = append(rollback, phase{name, func(c context.Context) bool {
					if calls != i || c.Err() != nil {
						t.Fatal("recovery order or context")
					}
					calls++
					return i != interrupt
				}})
			}
			got := cutover(ctx, steps, rollback)
			cancel()
			if fail == len(stages) {
				if got.Code != "ok" || got.Report != nil || calls != 0 {
					t.Fatal(got)
				}
				continue
			}
			want, step := "restored", "restored"
			if interrupt < len(recovery) {
				want, step = "unknown", recovery[interrupt]
			}
			if got.Code != want || got.Report == nil || got.Report.Stage != stages[fail] || got.Report.Recovery != step || calls != min(interrupt+1, len(recovery)) {
				t.Fatalf("step %d recovery %d: %+v", fail, interrupt, got)
			}
		}
	}
}
func TestImportEvidence(t *testing.T) {
	for _, ids := range [][3]string{{"", "s", "p"}, {"t", "", "p"}, {"t", "s", ""}} {
		if id, issue := sourceIdentity(ids[0], ids[1], ids[2]); id != "" || issue == "" {
			t.Fatal(ids)
		}
	}
	p := map[string]string{"Id": "x.timer", "LoadState": "loaded", "ActiveState": "active", "UnitFileState": "other"}
	if observed("x.timer", p) != (TimerState{"active", "unknown"}) || observed("y.timer", p) != (TimerState{"unknown", "unknown"}) {
		t.Fatal("unverified status")
	}
}
func TestImportRetry(t *testing.T) {
	source := "example.timer"
	base, digest := importName(source), hash("same")
	files := map[string]bool{}
	choose := func() string { return availableTarget(base, digest, func(path string) bool { return !files[path] }) }
	if choose() != base {
		t.Fatal("initial name")
	}
	files[versionPath(base, "r"+digest)] = true
	next := choose()
	if next == base || !importTarget(source, next) || importTarget("other.timer", next) || importTarget(source, candidate(base, importSlots)) {
		t.Fatal(next)
	}
	delete(files, versionPath(base, "r"+digest))
	for _, path := range []string{units + next, units + (Draft{Name: next}).service(), timersDir + "/" + next} {
		files[path] = true
		if choose() != "" {
			t.Fatal("duplicate", path)
		}
		delete(files, path)
	}
	for i := range importSlots {
		files[versionPath(candidate(base, i), "n"+digest)] = true
	}
	if choose() != "" {
		t.Fatal("occupied")
	}
}

func TestImportRejectsPolicy(t *testing.T) {
	for _, d := range []Draft{{Timeout: 1}, {Retries: 1, Interval: 1}, {Interval: 1}, {Success: "qishu-next.timer"}} {
		d.Source = "backup.timer"
		if Edit(t.Context(), Request{Action: "previewImport", Draft: d}).Code != "invalid" {
			t.Fatal("preview", d)
		}
		d.Name = importName(d.Source)
		d.User = "root"
		d.Revision = hash("preview")
		if Edit(t.Context(), Request{Action: "import", Draft: d, Confirmed: true, AuthorizedTarget: d.Name}).Code != "invalid" {
			t.Fatal("commit", d)
		}
	}
}

func TestImportedSuccessTarget(t *testing.T) {
	target := Draft{Source: "backup.timer", Name: importName("backup.timer"), User: "demo"}
	middle := Draft{Name: "qishu-middle.timer", User: "demo", Success: target.Name}
	lookup := func(name string) (Draft, bool) {
		if name == middle.Name {
			return middle, true
		}
		return target, name == target.Name
	}
	for _, name := range []string{target.Name, middle.Name} {
		parent := Draft{Name: "qishu-parent.timer", User: "demo", Success: name}
		for _, off := range []bool{false, true} {
			if validChain(parent, lookup, func(source string) bool { return source == target.Source && off }) != off {
				t.Fatal(name, off)
			}
		}
	}
}
