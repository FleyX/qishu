package tasks

import (
	"context"
	"golang.org/x/sys/unix"
	"os"
	"qishu/internal/database"
	"qishu/internal/database/schema"
	"strings"
	"testing"
	"time"
)

func TestControlSnapshot(t *testing.T) {
	d := Draft{Name: "qishu-demo.timer", Revision: "original"}
	timer := map[string]string{"Id": d.Name, "Job": "", "UnitFileState": "disabled", "ActiveState": "inactive"}
	service := map[string]string{"Id": d.service(), "Job": "32", "ActiveState": "activating", "MainPID": "125", "ControlPID": "0", "InvocationID": strings.Repeat("a", 32)}
	for _, p := range []map[string]string{timer, service} {
		for _, k := range strings.Fields("RequiredBy WantedBy BoundBy ConsistsOf TriggeredBy PropagatesStopTo OnSuccess OnFailure") {
			p[k] = ""
		}
	}
	service["TriggeredBy"] = d.Name
	c := snapshotControl(d, timer, service)
	if c == nil || c.Enabled || !c.Running || len(c.Dependencies) != 0 {
		t.Fatal(c)
	}
	first := baseline(d, c)
	service["InvocationID"] = strings.Repeat("b", 32)
	if baseline(d, snapshotControl(d, timer, service)) == first {
		t.Fatal("stale run")
	}
	d.Revision = "replacement"
	if baseline(d, c) == first {
		t.Fatal("stale configuration")
	}
	timer["UnitFileState"] = "enabled"
	if snapshotControl(d, timer, service) != nil {
		t.Fatal("mixed schedule")
	}
	timer["ActiveState"] = "active"
	timer["WantedBy"] = "timers.target"
	service["RequiredBy"] = "other.service"
	if got := snapshotControl(d, timer, service); got == nil || !got.Enabled || strings.Join(got.Dependencies, ",") != "other.service" {
		t.Fatal(got)
	}
	delete(service, "InvocationID")
	if snapshotControl(d, timer, service) != nil {
		t.Fatal("missing execution")
	}
	service["MainPID"] = "0"
	service["ActiveState"] = "failed"
	if snapshotControl(d, timer, service) != nil {
		t.Fatal("queued job")
	}
	service["Job"] = ""
	delete(timer, "RequiredBy")
	if snapshotControl(d, timer, service) != nil {
		t.Fatal("unknown dependency")
	}
}

func TestControlRejectsUnsafeRequests(t *testing.T) {
	for _, a := range strings.Fields("enable disable run stop delete") {
		d := Draft{Name: "qishu-demo.timer", Revision: strings.Repeat("a", 64)}
		for _, q := range []Request{{Action: a, Draft: d}, {Action: a, Confirmed: true, Draft: Draft{Name: d.Name}}, {Action: a, Confirmed: true, Draft: Draft{Name: "../demo.timer", Revision: d.Revision}}, {Action: a, Confirmed: true, Draft: Draft{Name: d.Name, Revision: d.Revision, User: "root"}}} {
			if !q.ControlChange() || Edit(t.Context(), q).Code != "invalid" {
				t.Fatal(a)
			}
		}
	}
}

func TestDeleteRejectsIdenticalReplacement(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/demo.service"
	tmp := dir + "/moved"
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(name, []byte("same"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(path)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	held := map[string]*os.File{path: f}
	if !sameUnits(held) || os.Rename(path, tmp) != nil || !sameUnit(f, tmp) {
		t.Fatal("original")
	}
	write(path)
	if sameUnits(held) {
		t.Fatal("replacement after disable")
	}
	if os.Rename(path, tmp) != nil || sameUnit(f, tmp) {
		t.Fatal("replacement during move")
	}
	write(path)
	if restoreUnit(tmp, path) != unix.EEXIST {
		t.Fatal("overwrote replacement")
	}
}

func TestManualStopEvidence(t *testing.T) {
	const service = "qishu-demo.service"
	id := strings.Repeat("a", 32)
	other := strings.Repeat("b", 32)
	p := map[string]string{"Id": service, "InvocationID": id, "Result": "signal", "ExecMainCode": "2", "ExecMainStatus": "15", "ActiveState": "failed", "MainPID": "0", "ControlPID": "0", "Job": ""}
	if !terminated(service, id, p) || terminated(service, other, p) || terminated("other.service", id, p) {
		t.Fatal("wrong target")
	}
	for k, v := range map[string]string{"Result": "timeout", "ExecMainCode": "1", "ExecMainStatus": "9", "MainPID": "12", "Job": "1"} {
		old := p[k]
		p[k] = v
		if terminated(service, id, p) {
			t.Fatal(k)
		}
		p[k] = old
	}
	m := map[string]any{"_UID": "0", "_TRANSPORT": "journal", "_SYSTEMD_UNIT": "qishu-helper.service", "QISHU_STOP_SERVICE": service, "QISHU_STOP_ID": id}
	if stopID(service, m) != id || stopID("other.service", m) != "" {
		t.Fatal("service")
	}
	for k, v := range map[string]string{"_UID": "1000", "_TRANSPORT": "stdout", "_SYSTEMD_UNIT": "qishu.service", "QISHU_STOP_ID": "bad"} {
		old := m[k]
		m[k] = v
		if stopID(service, m) != "" {
			t.Fatal(k)
		}
		m[k] = old
	}
	now := time.Now()
	failure := func(key, result string) Run {
		r := Run{ID: key, Result: "unknown"}
		r.event(map[string]any{"MESSAGE_ID": "d9b373ed55a64feb8242e02dbe79a49c", "UNIT_RESULT": result}, now.UnixMilli())
		r.applyStop(stopID(service, m) == key)
		return r
	}
	for _, reason := range []string{"", "timeout", "exit-code", "oom-kill"} {
		if failure(id, reason).Result != "failed" {
			t.Fatal(reason)
		}
	}
	ctx := t.Context()
	db, err := database.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := Archive{DB: db, Now: func() time.Time { return now }, Read: func(context.Context, string, string) (Evidence, error) {
		return Evidence{Service: service, Runs: []Run{failure(id, "signal"), failure(other, "signal")}}, nil
	}}
	h, err := a.History(ctx, "qishu-demo.timer")
	if err != nil || len(h.Items) != 2 {
		t.Fatal(h, err)
	}
	for _, r := range h.Items {
		if r.ID == id && r.Result != "stopped" {
			t.Fatal(r)
		}
	}
	rows, err := schema.New(db).PendingFailures(ctx, schema.PendingFailuresParams{Until: now.UnixMilli()})
	if err != nil || len(rows) != 1 || rows[0].Invocation != other {
		t.Fatal(rows, err)
	}
}

func TestChildProcessBlocksStopConfirmation(t *testing.T) {
	dir := t.TempDir()
	for _, v := range []string{"populated 1", "frozen 0", "populated 0"} {
		if err := os.WriteFile(dir+"/cgroup.events", []byte(v+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if groupPopulated(dir, false) != (v == "populated 0") || groupPopulated(dir, true) != (v == "populated 1") {
			t.Fatal(v)
		}
	}
	if !groupPopulated(dir+"/removed", false) {
		t.Fatal("removed group")
	}
}

func TestStopRequiresUnchangedSchedule(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		before := &Control{Enabled: enabled, Running: true}
		if !executionVerified(before, &Control{Enabled: enabled}) || executionVerified(before, &Control{Enabled: !enabled}) || executionVerified(before, before) || executionVerified(before, nil) {
			t.Fatal(enabled)
		}
	}
}

func TestRootControlTarget(t *testing.T) {
	d := Draft{Name: "qishu-demo.timer", User: "root", Revision: "current"}
	if editRevision(d, true) == editRevision(d, false) {
		t.Fatal("schedule change did not invalidate edit")
	}
	for _, action := range []string{"run", "enable", "disable", "stop", "delete", "inspect"} {
		for _, target := range []string{"", "qishu-other.timer", d.Name} {
			q := Request{Action: action, Draft: Draft{Name: d.Name}, AuthorizedTarget: target}
			if controlAuthorized(q, d) != (target == d.Name || action != "run" && action != "enable") {
				t.Fatal(action, target)
			}
		}
	}
}
