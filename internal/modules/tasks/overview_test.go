package tasks

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"qishu/internal/database"
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
	"time"
)

func TestProtectionOverview(t *testing.T) {
	p := ProtectionPlan{Timer: "qishu-replica_demo.timer", Kind: "local", Dataset: "a", Target: "b/c", Recursive: true}
	s := PlanSummary{Timer: p.Timer, Kind: p.Kind, Target: p.Target, At: 20, Success: 10, Result: "failed"}
	points := map[string]zfs.PointIdentity{
		"a":       {PoolID: "1", GUID: "2", TXG: "1"},
		"a/x":     {PoolID: "1", GUID: "3", TXG: "2"},
		"a/x@s":   {PoolID: "1", GUID: "4", TXG: "3", Created: 50},
		"b/c/x@s": {PoolID: "5", GUID: "4", TXG: "4", Created: 50},
	}
	d := DrillRecord{Point: "a/x@s", Identity: [][3]string{{"a", "2", "1"}, {"a/x", "3", "2"}, {"a/x@s", "4", "3"}}, Status: "verified", At: 10, Readable: true, Integrity: "none"}
	ev := ProtectionEvidence{Plans: []ProtectionPlan{p, {Kind: "cloud"}}, Drills: []DrillRecord{{Point: d.Point, At: 20, Status: "failed"}, d}}
	inv := zfs.Snapshots{Available: true}
	read := func() *Coverage {
		v := coverage(points, inv, ev, []PlanSummary{s, {Kind: "cloud", Success: 99}})
		if len(v.Cloud) != 1 || v.Rows[0].State != "none" && !v.Partial {
			t.Fatal(v)
		}
		return v.Rows[1]
	}
	r := read()
	if r.State != "copy" || r.Plans[0].Target != "b/c/x" || len(r.Drills) != 2 || r.Drills[0].Result != "failed" || !r.Drills[1].Current || r.Drills[1].Integrity != "none" {
		t.Fatal(r)
	}
	delete(points, "b/c/x@s")
	points["a/x"] = zfs.PointIdentity{PoolID: "1", GUID: "7", TXG: "2"}
	if r = read(); r.State != "local" || r.Drills[1].Current {
		t.Fatal(r)
	}
	inv.Failed = []string{"b"}
	if r = read(); r.State != "unknown" || len(r.Copies) != 0 {
		t.Fatal(r)
	}
}

func TestProtectionPlan(t *testing.T) {
	c := replicaConfig{Replication: Replication{Direction: "pull", Peer: "private_peer", Source: "src/a", Target: "dst/b"}, Anchor: hash("id")}
	d := Draft{Name: "qishu-replica_" + hash(c.Target)[:20] + ".timer", User: "root", Calendar: "daily", Script: replicaMarker + "pull\nexec /usr/bin/python3 -I - run " + c.encoded() + " <<'PY'\n" + replicationBody + "PY\n"}
	cloud := func(Draft) bool { return false }
	p, ok := protectionPlan(d, cloud)
	raw, _ := json.Marshal(p)
	if !ok || p.Dataset != "dst/b" || p.Target != "src/a" || strings.Contains(string(raw), "private_peer") {
		t.Fatal(p)
	}
	d.Script += "# changed"
	if _, ok := protectionPlan(d, cloud); ok {
		t.Fatal("changed template")
	}
}

func TestOverviewDrillArchives(t *testing.T) {
	code := `
from pathlib import Path
temp=tempfile.TemporaryDirectory()
ROOT=temp.name
original=os.fstat
def fake(fd):
    s=list(original(fd))
    s[4]=0
    return os.stat_result(s)
os.fstat=fake
point='pool/x@s'
rows=[['pool','1','1'],['pool/x','2','2'],[point,'3','3']]
r=dict(version=1,point=point,identity=rows,guid='3',anchor=digest(rows),at=1,end=2,status='verified',
       invocation='a'*32,previous=[],leftover='',clone=['pool/qishu_drill_'+'a'*24,'4','4'],
       marker='b'*48,reference=digest([]),actual=digest([]),readable=True,samples=0,integrity='none')
def save(name,record):
    path=Path(ROOT)/(digest(point)+name)
    path.write_text(json.dumps(record))
    path.chmod(0o600)
save('.'+'c'*24,dict(r,end=5000))
for i in range(3000):
    save('.'+format(i,'024x'), dict(r,at=i+2,end=i+3))
save('',dict(r,invocation='bad'))
for i,bad in enumerate([dict(marker='a'*47),dict(anchor='a'*64),dict(samples=1),dict(status='failed'),
                        dict(clone=['pool/qishu_drill_'+'a'*25,'4','4'])]):
    save('.'+str(i)*24,dict(r,**bad))
`
	cmd := exec.Command("python3", "-I", "-c", "__name__='test'\n"+drillBody+code+overviewBody)
	raw, err := cmd.CombinedOutput()
	var v ProtectionEvidence
	if err != nil || json.Unmarshal(raw, &v) != nil || !v.Partial || len(v.Drills) != 2 || v.Drills[0].At != 3001 || v.Drills[1].End != 5000 || v.Drills[0].Integrity != "none" || strings.Contains(string(raw), "marker") {
		t.Fatal(err, string(raw))
	}
}

func TestProtectionScheduleDrift(t *testing.T) {
	j := syntheticJob()
	p, ok := protectionPlan(Draft{Name: j.Timer, User: "root", Calendar: "daily", Script: j.script()}, nil)
	if !ok {
		t.Fatal("schedule")
	}
	inv := zfs.Snapshots{Available: true}
	points := map[string]zfs.PointIdentity{"tank": {PoolID: "8", GUID: "1"}, "tank/a b": {PoolID: "8", GUID: "2"}}
	read := func() Overview {
		return coverage(points, inv, ProtectionEvidence{Plans: []ProtectionPlan{p}}, []PlanSummary{{Kind: "snapshot"}})
	}
	if read().Rows[0].Plans[0].Partial {
		t.Fatal("valid scope")
	}
	points["tank/a b"] = zfs.PointIdentity{PoolID: "8", GUID: "3"}
	if !read().Rows[0].Plans[0].Partial {
		t.Fatal("replacement")
	}
	points["tank/new"] = zfs.PointIdentity{PoolID: "8", GUID: "4"}
	if len(read().Rows[2].Plans) != 0 {
		t.Fatal("new descendant")
	}
}

func TestProtectionRetention(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p := ProtectionPlan{Timer: "qishu-demo.timer"}
	task := Task{Owner: "managed"}
	service := "qishu-demo.service"
	current := Evidence{Service: service}
	var readErr error
	now := time.Unix(1800000000, 0)
	a := Archive{DB: db, Now: func() time.Time { return now }, Read: func(context.Context, string, string) (Evidence, error) { return current, readErr }}
	cutoff := a.Cutoff()
	current.Runs = []Run{{ID: strings.Repeat("a", 32), Result: "success", End: cutoff}}
	if s := a.summarize(ctx, p, task); s.Result != "success" || s.Success != cutoff {
		t.Fatal(s)
	}
	if err := a.save(ctx, p.Timer, Evidence{Service: "other.service", Runs: []Run{{ID: strings.Repeat("b", 32), Result: "success", End: cutoff + 800}}}); err != nil {
		t.Fatal(err)
	}
	current = Evidence{}
	readErr = ErrTarget
	if s := a.summarize(ctx, p, task); !s.Partial || s.Success != cutoff || s.Result != "unknown" {
		t.Fatal(s)
	}
	readErr = nil
	current.Service = service
	for i := 1; i <= 501; i++ {
		current.Runs = append(current.Runs, Run{ID: fmt.Sprintf("%032x", i), Result: "failed", End: cutoff + int64(i)})
	}
	if s := a.summarize(ctx, p, task); s.Partial || s.Result != "failed" || s.Success != cutoff || s.At != cutoff+501 {
		t.Fatal(s)
	}
	now = now.Add(time.Millisecond)
	if s := a.summarize(ctx, p, task); s.Success != 0 {
		t.Fatal(s)
	}
	current = Evidence{Service: "other.service"}
	if s := a.summarize(ctx, p, task); !s.Partial || s.Success != 0 || s.Result != "unknown" {
		t.Fatal(s)
	}
}

func TestProtectionFrameBudget(t *testing.T) {
	ev := ProtectionEvidence{Plans: []ProtectionPlan{{Timer: "qishu-demo.timer"}}}
	for i := 0; i < 2048; i++ {
		d := DrillRecord{Point: fmt.Sprint(i) + strings.Repeat("x", 240)}
		ev.Drills = append(ev.Drills, d, d)
	}
	out := ev.Bounded(1 << 20)
	raw, _ := json.Marshal(out)
	if !out.Partial || len(out.Plans) != 1 || len(out.Drills) == 0 || len(out.Drills)%2 != 0 || len(raw) >= 1<<20 {
		t.Fatal(len(raw), out.Partial, len(out.Plans), len(out.Drills))
	}
}

func TestProtectionDraftFiles(t *testing.T) {
	for _, r := range []Replication{{Source: "a", Target: "b/x"}, {Source: "a", Target: "b/x", Peer: "remote", Direction: "push"}, {Source: "a", Target: "a@s", Direction: "drill"}} {
		name, body := r.unitTemplate()
		mode := r.Direction
		if mode == "" {
			mode = "local"
		}
		config := replicaConfig{Replication: r, Anchor: hash("anchor")}
		d := Draft{Name: name + ".timer", Calendar: "daily", User: "root", Script: replicaMarker + mode + "\nexec /usr/bin/python3 -I - run " + config.encoded() + " <<'PY'\n" + body + "PY\n"}
		indexVersions(&d, Draft{})
		files := d.render("0:0")
		files[d.path()] = d.Script
		read := func(path string) (string, bool) { v, ok := files[path]; return v, ok }
		loaded, reason := loadDraft(d.Name, map[string]string{"root": "0:0"}, false, read)
		p, ok := protectionPlan(loaded, nil)
		if !ok || p.Kind != mode || reason != "" {
			t.Fatal(mode, p, reason)
		}
		_, task, anchor, found := readReplica(d.Name, read)
		if r.Direction == "drill" {
			if found {
				t.Fatal("drill listed as replication")
			}
		} else {
			if !found || anchor != config.Anchor || !task.matches(r, task.Version) || task.Version == "" || task.Timer != d.Name || task.Calendar != d.Calendar {
				t.Fatal("missing replica configuration")
			}
			raw, _ := json.Marshal(task)
			if strings.Contains(string(raw), anchor) || strings.Contains(string(raw), "script") {
				t.Fatal("private plan data")
			}
		}
		files[d.path()] += "changed"
		if _, _, _, found := readReplica(d.Name, read); found {
			t.Fatal("unverified replica script")
		}
		if _, reason := loadDraft(d.Name, map[string]string{"root": "0:0"}, false, read); reason != "script_changed" {
			t.Fatal(reason)
		}
	}
}
