package helper

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
	"time"
)

func temporary(t *testing.T) endpoint {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0710); err != nil {
		t.Fatal(err)
	}
	uid := uint32(os.Geteuid())
	return endpoint{false, filepath.Join(dir, "helper.sock"), uid, uint32(os.Getegid()), uid}
}

func start(t *testing.T, e endpoint) func() {
	t.Helper()
	l, err := e.listen()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := e.serve(ctx, l); err != nil {
			t.Error(err)
		}
	}()
	stop := func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

func TestRecovery(t *testing.T) {
	e := temporary(t)
	available := func() bool { return probe(t.Context(), e.path, e.owner) }
	if available() {
		t.Fatal("offline")
	}
	stop := start(t, e)
	if !available() || probe(t.Context(), e.path, e.owner+1) {
		t.Fatal("server identity")
	}
	if err := os.Chmod(e.path, 0600); err != nil {
		t.Fatal(err)
	}
	if available() {
		t.Fatal("unsafe mode")
	}
	stop()
	if available() {
		t.Fatal("stale capability")
	}
	stop = start(t, e)
	if !available() {
		t.Fatal("restart")
	}
	stop()
	e.caller++
	start(t, e)
	if available() {
		t.Fatal("caller identity")
	}
}

func TestRejectFrames(t *testing.T) {
	e := temporary(t)
	start(t, e)
	for _, frame := range []string{protectionFrame, "task protection wake\n", "task a.service \n", "task a.timer --all\n", "task ../a.timer \n", "task a.timer \ntask b.timer \n", "exec id\n", "diagnose ../x\n", "diagnose /x\n", request + "x", request + request, strings.Repeat("a", 4096), ""} {
		c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: e.path, Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(2 * timeout))
		if frame != "" {
			if _, err := io.WriteString(c, frame); err != nil {
				t.Fatal(err)
			}
			c.CloseWrite()
		}
		b, err := io.ReadAll(c)
		c.Close()
		if len(b) != 0 || os.IsTimeout(err) {
			t.Fatalf("unexpected response %q, %v", b, err)
		}
	}
	if !probe(t.Context(), e.path, e.owner) {
		t.Fatal("blocked")
	}
}

func TestUnsafePaths(t *testing.T) {
	e := temporary(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Dir(e.path), link); err != nil {
		t.Fatal(err)
	}
	linked := e
	linked.path = filepath.Join(link, "helper.sock")
	if l, err := linked.listen(); err == nil {
		l.Close()
		t.Fatal("directory link")
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, e.path); err != nil {
		t.Fatal(err)
	}
	if l, err := e.listen(); err == nil {
		l.Close()
		t.Fatal("socket link")
	}
	if !e.matches(target, 0600) {
		t.Fatal("target changed")
	}
}

func TestHelperIdentity(t *testing.T) {
	if os.Getuid() != 0 && Run(t.Context()) == nil {
		t.Fatal("non-root")
	}
}

func TestQueuedTaskDeadline(t *testing.T) {
	now := time.Now()
	f := taskFrame{Deadline: now.Add(taskTimeout)}
	if !f.validAt(now) || f.validAt(f.Deadline) || f.validAt(now.Add(38*time.Second)) || f.validAt(now.Add(-time.Second)) {
		t.Fatal("queue deadline")
	}
}

func TestFrameRouting(t *testing.T) {
	evidence := "task demo.timer " + strings.Repeat("a", 32) + "\n"
	editor := `{"request":{"action":"preview"}}`
	for _, tt := range []struct{ body, kind string }{
		{listenersFrame, "listeners"}, {listenersFrame + listenersFrame, ""}, {"network listeners 1\n", ""},
		{eventsFrame, "poolEvents"}, {eventsFrame + eventsFrame, ""}, {"zfs events tank\n", ""}, {request, "diagnose"}, {"task demo.timer \n", "task"}, {evidence, "task"},
		{editor, "editor"}, {editor + strings.Repeat(" ", frameLimit-len(editor)), "editor"},
		{editor + strings.Repeat(" ", frameLimit-len(editor)+1), ""},
		{"task " + strings.Repeat("x", 295), "task"}, {"task " + strings.Repeat("x", 296), ""},
		{request + editor, ""}, {"", ""},
	} {
		kind, body, err := readFrame(strings.NewReader(tt.body))
		if kind != tt.kind || (err == nil) != (tt.kind != "") || (err == nil && string(body) != tt.body) {
			t.Fatalf("size=%d kind=%q want=%q err=%v", len(tt.body), kind, tt.kind, err)
		}
	}
}

func TestMountFrame(t *testing.T) {
	now := time.Now()
	frame := func(body string) string {
		return `{"deadline":"` + now.Add(time.Second).Format(time.RFC3339Nano) + `",` + body + `}`
	}
	valid := frame(`"mount":{"action":"mount","device":"sdb","path":"/mnt/group/data-1"}`)
	if f, ok := decodeEditor([]byte(valid), now); !ok || f.Mount == nil || f.Request != nil {
		t.Fatal("valid frame")
	}
	for _, payload := range []string{valid + valid, valid + strings.Repeat(" ", frameLimit), `{"mount":{"action":"list"}}`, frame(`"mount":{"action":"list"},"request":{}`), frame(`"mount":{"action":"list","command":"bad"}`), frame(`"mount":{"action":"mount","device":"sdb","path":"/srv/../etc"}`), frame(`"mount":{"action":"unmount","device":"sda","path":"/srv/data","confirmed":true}`), frame(`"mount":{"action":"force"}`)} {
		if _, ok := decodeEditor([]byte(payload), now); ok {
			t.Fatal("unsafe frame")
		}
	}
	if _, ok := decodeEditor([]byte(valid), now.Add(2*time.Second)); ok {
		t.Fatal("expired frame")
	}
}

func TestDatasetFrame(t *testing.T) {
	now := time.Now()
	prefix := `{"deadline":"` + now.Add(time.Second).Format(time.RFC3339Nano) + `","dataset":{"owner":"` + strings.Repeat("a", 64) + `","change":{"action":"edit","name":"tank/docs","values":{"compression":"lz4"}}}`
	if _, ok := decodeEditor([]byte(prefix+"}"), now); !ok {
		t.Fatal("valid")
	}
	for _, v := range []string{prefix + `,"mount":{"action":"list"}}`, prefix + `,"request":{}}`, strings.Replace(prefix, "compression", "exec", 1) + "}", strings.Replace(prefix, "tank/docs", "tank/..", 1) + "}"} {
		if _, ok := decodeEditor([]byte(v), now); ok {
			t.Fatal("invalid frame")
		}
	}
}

func TestDatasetTicket(t *testing.T) {
	g := tickets{}
	d := datasetFrame{Owner: strings.Repeat("a", 64)}
	calls := 0
	run := func(_ context.Context, q zfs.Change, _ string) zfs.Report {
		if !q.Confirmed {
			return zfs.Report{Code: "preview", Version: "baseline"}
		}
		calls++
		if q.Version != "baseline" {
			t.Fatal(q.Version)
		}
		return zfs.Report{Code: "ok"}
	}
	token := g.apply(t.Context(), d, run).Version
	d.Change.Confirmed = true
	d.Change.Version = token
	if g.apply(t.Context(), d, run).Code != "ok" || g.apply(t.Context(), d, run).Code != "changed" || calls != 1 {
		t.Fatal("replay")
	}
}

func TestVolumeFrame(t *testing.T) {
	now := time.Now()
	wrap := func(fields string) []byte {
		return []byte(`{"deadline":"` + now.Add(time.Second).Format(time.RFC3339Nano) + `",` + fields + `}`)
	}
	fields := `"volume":{"owner":"` + strings.Repeat("a", 64) + `","query":{"action":"grow","name":"tank/v","mib":16}}`
	if _, ok := decodeEditor(wrap(fields), now); !ok {
		t.Fatal("volume frame")
	}
	dataset := `"dataset":{"owner":"` + strings.Repeat("b", 64) + `","change":{"action":"edit","name":"tank/docs","values":{"compression":"lz4"}}}`
	// 六类操作的全部 64 种组合都由同一互斥判断处理。
	deletion := `"delete":{"name":"tank/docs","owner":"` + strings.Repeat("c", 64) + `"}`
	id := strings.Repeat("a", 64)
	replacement := `"replacement":{"owner":"` + id + `","change":{"pool":"tank","position":"data.0.0","target":"` + id + `","revision":"` + id + `"}}`
	actions := []string{replacement, fields, dataset, deletion, `"mount":{"action":"list"}`, `"request":{}`}
	for mask := 0; mask < 1<<len(actions); mask++ {
		var chosen []string
		for i, a := range actions {
			if mask&(1<<i) != 0 {
				chosen = append(chosen, a)
			}
		}
		body := wrap(strings.Join(chosen, ","))
		if mask == 0 {
			body = []byte(strings.Replace(string(body), ",}", "}", 1))
		}
		if _, ok := decodeEditor(body, now); ok != (len(chosen) == 1) {
			t.Fatalf("mask %d", mask)
		}
	}
	for _, bad := range []string{
		dataset + "," + fields,
		strings.Replace(fields, "grow", "destroy", 1),
		strings.Replace(fields, "16", `16,"confirmed":true`, 1),
		strings.Replace(fields, "16", `16,"command":"bad"`, 1),
	} {
		if _, ok := decodeEditor(wrap(bad), now); ok {
			t.Fatal("unsafe volume frame")
		}
	}
}

func TestDeleteDatasetFrame(t *testing.T) {
	now := time.Now()
	frame := func(body string) bool {
		_, ok := decodeEditor([]byte(`{"deadline":"`+now.Add(time.Second).Format(time.RFC3339Nano)+`","delete":`+body+`}`), now)
		return ok
	}
	if !frame(`{"name":"tank/data","owner":"` + strings.Repeat("a", 64) + `"}`) {
		t.Fatal("preview rejected")
	}
	if frame(`{"name":"tank/data"}`) {
		t.Fatal("missing owner")
	}
	owner := `{"owner":"` + strings.Repeat("a", 64) + `",`
	for _, payload := range []string{owner + `"name":"tank"}`, owner + `"name":"tank/data","password":"secret"}`, owner + `"name":"tank/data","confirmed":true}`, owner + `"name":"tank/data"},"mount":{"action":"list"}`, owner + `"name":"tank/data"},"request":{}`} {
		if frame(payload) {
			t.Fatal("unsafe frame")
		}
	}
}

func TestCreateSnapshotFrame(t *testing.T) {
	now := time.Now()
	prefix := `{"deadline":"` + now.Add(time.Second).Format(time.RFC3339Nano) + `","snapshot":{"dataset":"tank","name":"manual"`
	owner := `,"owner":"` + strings.Repeat("a", 64) + `"`
	for _, suffix := range []string{owner + "}}", "}}", owner + `,"confirmed":true}}`, owner + `,"command":"destroy"}}`, owner + `},"mount":{"action":"list"}}`} {
		_, ok := decodeEditor([]byte(prefix+suffix), now)
		if ok != (suffix == owner+"}}") {
			t.Fatal(suffix)
		}
	}
}

func TestScheduleFrame(t *testing.T) {
	now := time.Now()
	name := "qishu-snap_test.timer"
	body := []byte(`{"deadline":"` + now.Add(time.Second).Format(time.RFC3339Nano) + `","request":{"action":"saveSchedule","draft":{"name":"` + name + `","calendar":"daily"},"authorizedTarget":"` + name + `","owner":"` + strings.Repeat("a", 64) + `","confirmed":true,"version":"` + strings.Repeat("b", 64) + `","schedule":{"dataset":"tank","start":"00:00","end":"24:00","poolId":"8","items":[{"dataset":"tank","kind":"filesystem","id":"1","state":"pending"}]}}}`)
	f, ok := decodeEditor(body, now)
	if !ok || f.Request == nil || !f.Request.IsSchedule() || f.Request.AuthorizedTarget != name || f.Request.Schedule.Items[0].ID != "1" {
		t.Fatal("schedule authorization")
	}
	if _, ok := decodeEditor(body, now.Add(2*time.Second)); ok {
		t.Fatal("expired frame")
	}
}

func TestReplicationFrame(t *testing.T) {
	now := time.Now().UTC()
	frame := `{"deadline":"` + now.Add(time.Second).Format(time.RFC3339Nano) + `","request":{"action":"previewReplication","owner":"` + strings.Repeat("a", 64) + `","replication":{"source":"tank","target":"backup/copy"}}}`
	if _, ok := decodeEditor([]byte(frame), now); !ok {
		t.Fatal("valid preview")
	}
	for _, bad := range []string{
		strings.Replace(frame, `"owner":`, `"allowWake":true,"owner":`, 1),
		strings.Replace(frame, "backup/copy", "tank/copy", 1),
		strings.Replace(frame, "previewReplication", "runReplication", 1),
		strings.Replace(frame, `"replication":`, `"schedule":{},"replication":`, 1),
		strings.Replace(frame, "previewReplication", "save", 1),
		strings.Replace(frame, "owner", "unknown", 1),
	} {
		if _, ok := decodeEditor([]byte(bad), now); ok {
			t.Fatal("unsafe request")
		}
	}
	if _, ok := decodeEditor([]byte(frame), now.Add(time.Minute)); ok {
		t.Fatal("expired")
	}
}

func TestRestoreFrame(t *testing.T) {
	now := time.Now()
	prefix := `{"deadline":"` + now.Add(time.Second).Format(time.RFC3339Nano) + `","restore":{"action":"rollback","source":"tank/data@s","owner":"` + strings.Repeat("a", 64) + `"`
	for _, end := range []string{"}}", `,"password":"private"}}`, `,"confirmed":true}}`, `},"mount":{"action":"list"}}`, `,"target":"tank/b"}}`} {
		if _, ok := decodeEditor([]byte(prefix+end), now); ok != (end == "}}") {
			t.Fatal(end)
		}
	}
	prefix = strings.Replace(prefix, "rollback", "delete", 1)
	for _, end := range []string{"}}", `,"password":"private"}}`, `,"confirmed":true}}`, `},"mount":{"action":"list"}}`, `,"additional":["other@s"]}}`, `,"recursive":true,"additional":["tank@b"]}}`} {
		if _, ok := decodeEditor([]byte(prefix+end), now); ok != (end == "}}") {
			t.Fatal(end)
		}
	}
}

func TestDrillFrame(t *testing.T) {
	now := time.Now().UTC()
	frame := `{"deadline":"` + now.Add(time.Second).Format(time.RFC3339Nano) + `","request":{"action":"previewDrill","owner":"` + strings.Repeat("a", 64) + `","replication":{"direction":"drill","source":"vault","target":"vault@s"}}}`
	if _, ok := decodeEditor([]byte(frame), now); !ok {
		t.Fatal("preview")
	}
	for _, bad := range []string{strings.Replace(frame, `"owner":`, `"allowWake":true,"owner":`, 1), strings.Replace(frame, "vault@s", "other@s", 1), strings.Replace(frame, "previewDrill", "runDrill", 1), strings.Replace(frame, "previewDrill", "previewReplication", 1)} {
		if _, ok := decodeEditor([]byte(bad), now); ok {
			t.Fatal("unsafe drill")
		}
	}
}

func TestJournalRejectsInvalidFrames(t *testing.T) {
	if f, ok := parseJournal([]byte(`{"text":"abc","service":"demo.service"}`)); !ok || f.Text != "abc" {
		t.Fatal(f)
	}
	for _, body := range []string{`null`, `{}{}`, `{"level":"2","level":"3"}`, `{"text":"ok","file":"/tmp/demo"}`, `{"service":"../a.service"}`, `{"level":"8"}`} {
		if _, ok := parseJournal([]byte(body)); ok {
			t.Fatal(body)
		}
	}
	if _, _, err := readFrame(strings.NewReader("journal " + strings.Repeat("x", 4089))); err == nil {
		t.Fatal("oversized journal frame")
	}
}

func TestSmartFrame(t *testing.T) {
	now := time.Now()
	frame := func(body string) bool {
		_, ok := decodeEditor([]byte(`{"deadline":"`+now.Add(time.Second).Format(time.RFC3339Nano)+`","request":{`+body+`}}`), now)
		return ok
	}
	open := `"action":"openSmart","draft":{"name":"qishu-smart_guest.timer"}`
	if !frame(open) {
		t.Fatal("valid open")
	}
	for _, body := range []string{open + `,"credential":{}`, open + `,"replication":{}`, open + `,"schedule":{}`, open + `,"smart":{}`, `"action":"run","smart":{}`, `"action":"saveSmart","smart":{}`, `"action":"listReplication","owner":"` + strings.Repeat("a", 64) + `","smart":{}`} {
		if frame(body) {
			t.Fatal(body)
		}
	}
}
