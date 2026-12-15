package packages

import (
	"context"
	"encoding/json/v2"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestUpgradeGuard(t *testing.T) {
	f := Frame{Action: "prepare", Owner: strings.Repeat("a", 64), Digest: strings.Repeat("b", 64), Query: Request{"all", nil}, Target: "example:amd64=2"}
	var m Manager
	grant := m.Apply(t.Context(), f)
	if grant.Code != "ready" {
		t.Fatal(grant)
	}
	f.Action = "upgrade"
	f.Ticket = grant.Ticket
	f.Target = "example:amd64=3"
	if m.Apply(t.Context(), f).Code != "unavailable" {
		t.Fatal("target")
	}
	f.Target = m.grant.Target
	m.expires = time.Now()
	if m.Apply(t.Context(), f).Code != "unavailable" {
		t.Fatal("expired")
	}
	for _, reason := range []string{"interrupted", "apt", "completed"} {
		r := classify(Result{Reason: reason, Rows: []Actual{{Name: "example:amd64", Target: "2"}, {Name: "dep:amd64", Target: "1"}}}, "example:amd64 2 install ok half-configured\ndep:all 1 install ok installed", os.ErrNotExist)
		if r.Code != "partial" || r.Rows[1].Version != "1" {
			t.Fatal(r)
		}
	}
}

// 只允许一次性 Debian 容器主动提供合成方案，普通测试绝不提交变更。
func TestIsolatedUpgrade(t *testing.T) {
	want := os.Getenv("QISHU_DISPOSABLE_UPGRADE")
	if want == "" {
		t.Skip("需要一次性受控环境")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Fatal(err)
	}
	var report Report
	b, err := os.ReadFile("/fixture.json")
	if err != nil || json.Unmarshal(b, &report) != nil || len(report.Changes) == 0 {
		t.Fatal(err)
	}
	var target []string
	for _, p := range report.Changes {
		if !strings.HasPrefix(p.Name, "demo-") {
			t.Fatal(p)
		}
		target = append(target, p.Name+"="+p.Target)
	}
	q := Request{"all", nil}
	if os.Getenv("SINGLE") != "" {
		q = Request{"selected", []string{"demo-app:amd64"}}
	}
	f := Frame{Action: "prepare", Owner: strings.Repeat("a", 64), Query: q, Digest: report.Digest, Target: strings.Join(target, ",")}
	var m Manager
	f.Ticket = m.Apply(t.Context(), f).Ticket
	if want == "unavailable" {
		if f.Ticket != "" {
			t.Fatal("unsafe target accepted")
		}
		return
	}
	f.Action = "upgrade"
	r := m.Apply(t.Context(), f)
	if r.Code != "running" {
		t.Fatal(r)
	}
	for r.Code == "running" {
		time.Sleep(100 * time.Millisecond)
		r = m.Apply(t.Context(), Frame{Action: "status", Owner: f.Owner})
	}
	t.Log(r)
	if r.Reason != want || want == "completed" && r.Code != "success" || m.Apply(t.Context(), f).Code != "unavailable" {
		t.Fatal(r)
	}
	var restarted Manager
	if read := restarted.Apply(t.Context(), Frame{Action: "status", Owner: f.Owner}); read.Code != r.Code {
		t.Fatal(read)
	}
}

func TestRebootEvidence(t *testing.T) {
	for _, tc := range []struct {
		err         error
		extra, want string
	}{
		{nil, "", "yes"}, {os.ErrNotExist, "", "unknown"}, {os.ErrNotExist, "reboot-notifier:all 1 install ok installed", "unknown"}, {os.ErrPermission, "reboot-notifier:all 1 install ok installed", "unknown"},
	} {
		result := classify(Result{Reason: "completed", Reboot: "unknown", Rows: []Actual{{Name: "demo:amd64", Target: "2"}}}, "demo:amd64 2 install ok installed\n"+tc.extra, tc.err)
		if result.Code != "success" || result.Reboot != tc.want {
			t.Fatal(result)
		}
	}
}

func TestCanceledUpgrade(t *testing.T) {
	var m Manager
	f := Frame{Action: "prepare", Owner: strings.Repeat("a", 64), Digest: strings.Repeat("b", 64), Query: Request{"all", nil}, Target: "demo:amd64=2"}
	f.Ticket = m.Apply(t.Context(), f).Ticket
	f.Action = "upgrade"
	ctx, cancel := context.WithCancel(t.Context())
	m.mu.Lock()
	done := make(chan Result)
	go func() { done <- m.Apply(ctx, f) }()
	cancel()
	m.mu.Unlock()
	if r := <-done; r.Code != "unavailable" || m.latest.Code != "" || m.grant.Ticket == "" {
		t.Fatal(r)
	}
}

func TestJournalBoundary(t *testing.T) {
	d := t.TempDir()
	path := d + "/record"
	r := Result{Code: "running", ID: strings.Repeat("A", 26), Started: 1, Rows: []Actual{{Name: "demo:amd64", Target: "2"}}}
	allow := func() bool { return true }
	data, _ := json.Marshal(r)
	if !validRecord(r) {
		t.Fatal(r)
	}
	for _, b := range [][]byte{[]byte("{}"), append(data, ' '), make([]byte, journalLimit+1)} {
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readJournal(path); err == nil || save(path, r, allow) {
			t.Fatal("unsafe record")
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(d+"/missing", path); err != nil {
		t.Fatal(err)
	}
	if _, err := readJournal(path); err == nil || save(path, r, allow) {
		t.Fatal("link")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readJournal(path); err == nil {
			t.Fatal("foreign owner")
		}
		return
	}
	if save(path, r, func() bool { return false }) || !save(path, r, allow) {
		t.Fatal("acceptance")
	}
	if got, err := readJournal(path); err != nil || got.ID != r.ID {
		t.Fatal(got, err)
	}
	if err := os.Link(path, d+"/copy"); err != nil || save(path, r, allow) {
		t.Fatal("hard link", err)
	}
}

func TestVerificationLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", "exec yes 'demo:amd64 2 install ok installed'")
	r := verifyCommand(Result{Rows: []Actual{{Name: "demo:amd64", Target: "2", Version: "1", Status: "install ok installed"}}}, "completed", cmd)
	if r.Code != "unknown" || r.Reboot != "unknown" || r.Rows[0].Version != "" || r.Rows[0].Status != "" || ctx.Err() != nil || cmd.ProcessState == nil {
		t.Fatal(r)
	}
}

func TestExtraUpgrade(t *testing.T) {
	r := Report{Changes: []Row{{Name: "demo:amd64", Current: "1", Target: "2"}, {Name: "libdemo:amd64", Current: "1", Target: "2"}}}
	q := Request{"selected", []string{"demo:amd64"}}
	if r.Target(q) != "" {
		t.Fatal("extra upgrade")
	}
	r.Changes[1].Current = ""
	if r.Target(q) != "demo:amd64=2,libdemo:amd64=2" {
		t.Fatal("new dependency")
	}
}

func TestRebootReview(t *testing.T) {
	machine := strings.Repeat("a", 32)
	old := identifyBoot(machine, "11111111-1111-4111-8111-111111111111")
	now := identifyBoot(machine, "22222222-2222-4222-8222-222222222222")
	r := Result{Code: "success", Reason: "completed", Reboot: "yes", ID: strings.Repeat("A", 26), Started: 1, Rows: []Actual{{Name: "demo:amd64", Target: "2", Version: "2", Status: "install ok installed"}}}
	legacy, _ := json.Marshal(r)
	disk, err := json.Marshal(diskRecord{r, bootEvidence{}})
	if err != nil || string(legacy) != string(disk) || !validRecord(r) {
		t.Fatal(string(disk), err)
	}
	r.evidence = old
	disk, err = json.Marshal(diskRecord{r, old})
	var parsed diskRecord
	if err != nil || json.Unmarshal(disk, &parsed) != nil || parsed.bootEvidence != old || !validRecord(r) {
		t.Fatal(string(disk), err)
	}
	for _, bad := range []bootEvidence{{Machine: old.Machine}, {Boot: old.Boot}, {Machine: "?", Boot: old.Boot}} {
		copy := r
		copy.evidence = bad
		if validRecord(copy) {
			t.Fatal("invalid evidence")
		}
	}
	const ok = "demo:amd64 2 install ok installed"
	for _, tc := range []struct {
		current      bootEvidence
		marker       error
		output, want string
	}{
		{now, os.ErrNotExist, ok, "no"}, {old, os.ErrNotExist, ok, "unknown"},
		{identifyBoot(strings.Repeat("b", 32), "22222222-2222-4222-8222-222222222222"), os.ErrNotExist, ok, "unknown"},
		{identifyBoot(machine, "invalid"), os.ErrNotExist, ok, "unknown"},
		{now, nil, "", "yes"}, {now, os.ErrPermission, ok, "unknown"},
		{now, os.ErrNotExist, "demo:amd64 3 install ok installed", "unknown"},
		{now, os.ErrNotExist, "demo:amd64 2 install ok half-configured", "unknown"},
		{now, os.ErrNotExist, "invalid", "unknown"},
	} {
		got := reviewReboot(r, tc.current, func(v Result, _ string) Result {
			v.Rows = append([]Actual(nil), v.Rows...)
			v.Code = "unknown"
			return classify(v, tc.output, tc.marker)
		}, func() error { return tc.marker })
		body, err := json.Marshal(got)
		if got.Reboot != tc.want || got.RecordedReboot != "yes" || got.Rows[0] != r.Rows[0] || got.Code != "success" || validRecord(got) || err != nil || strings.Contains(string(body), old.Machine) || strings.Contains(string(body), old.Boot) {
			t.Fatal(string(body), err)
		}
	}
	for _, code := range []string{"success", "failed", "partial", "unknown"} {
		v := r
		v.Code = code
		if code == "success" {
			v.evidence = bootEvidence{}
		} else if validRecord(v) {
			t.Fatal(code)
		}
		if code == "unknown" {
			v.Reason = "interrupted"
		}
		got := reviewReboot(v, now, func(Result, string) Result { t.Fatal(code); return Result{} }, func() error { return os.ErrNotExist })
		if got.Reboot != "unknown" {
			t.Fatal(got)
		}
	}
}

// 仅在一次性来宾中用合成的上次启动记录联验真实 dpkg 查询。
func TestIsolatedRebootReview(t *testing.T) {
	if os.Getenv("QISHU_DISPOSABLE_REBOOT") != "demo" {
		t.Skip("需要一次性受控环境")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Fatal(err)
	}
	version, err := exec.Command("/usr/bin/dpkg-query", "-W", "-f=${Version}", "base-files").Output()
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir() + "/journal"
	r := Result{ID: strings.Repeat("A", 26), Started: 1, Code: "running", Rows: []Actual{{Name: "base-files:amd64", Target: string(version)}}}
	allow := func() bool { return true }
	if !save(path, r, allow) {
		t.Fatal("intent")
	}
	r = verify(r, "completed")
	r.Reboot = "yes"
	r.evidence = identifyBoot(strings.Repeat("a", 32), "11111111-1111-4111-8111-111111111111")
	if !save(path, r, allow) {
		t.Fatal("completion")
	}
	last, err := readJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	m := Manager{latest: last}
	got := m.Apply(t.Context(), Frame{Action: "status", Owner: strings.Repeat("a", 64)})
	if got.Reboot != "no" || got.RecordedReboot != "yes" || got.Code != "success" || m.latest.Reboot != "yes" {
		t.Fatal(got)
	}
}
