package tasks

import (
	"encoding/json"
	"os/exec"
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
)

func TestGoalEvidence(t *testing.T) {
	const now = 20000000
	const hour = 3600000
	id := zfs.PointIdentity{PoolID: "1", GUID: "2", TXG: "3"}
	key := GoalIdentity(id)
	g := Goal{Hours: [3]int64{1, 2, 3}}
	v := coverage(map[string]zfs.PointIdentity{"a": id, "a@s": {PoolID: "1", GUID: "4", TXG: "5", Created: now - hour}, "b@s": {PoolID: "6", GUID: "4"}}, zfs.Snapshots{Available: true}, ProtectionEvidence{Plans: []ProtectionPlan{{Dataset: "a", Kind: "push"}, {Kind: "cloud"}}}, []PlanSummary{{Kind: "push", Success: now}, {Kind: "cloud", Success: now}})
	r := v.Rows[0]
	var enabled [3]int64
	check := func(snapshot, offsite, drill string) {
		t.Helper()
		r.Evaluate(g, enabled, now)
		for i, want := range []string{snapshot, offsite, drill} {
			if r.Checks[i].State != want {
				t.Fatal(r.Checks)
			}
		}
	}
	if r.Identity != key || len(r.Copies) != 1 {
		t.Fatal(r)
	}
	check("met", "missing", "missing")
	r.Created--
	r.Offsite = now - 2*hour
	r.Drills = []DrillSummary{{At: now - 4*hour, End: now - 3*hour, Result: "verified", Readable: true, Current: true}, {At: now - 2, End: now, Result: "failed", Current: true}, {At: now - 1, End: now, Result: "verified", Readable: true}}
	check("overdue", "met", "met")
	r.Drills[0].End--
	r.Offsite--
	check("overdue", "overdue", "overdue")
	r.drillPartial = true
	r.Offsite = now + 1
	check("overdue", "unknown", "unknown")
	g.Excluded = true
	check("excluded", "excluded", "excluded")
	g.Excluded = false
	id.GUID = "7"
	r = coverage(map[string]zfs.PointIdentity{"a": id}, zfs.Snapshots{Available: true}, ProtectionEvidence{Offsite: map[string]int64{key: now}}, nil).Rows[0]
	if r.Identity == key {
		t.Fatal("replacement")
	}
	check("missing", "missing", "missing")
	enabled = [3]int64{now - hour, now - 2*hour, now - 3*hour}
	check("missing", "missing", "missing")
	for i := range enabled {
		enabled[i]--
	}
	check("overdue", "overdue", "overdue")
	for _, c := range r.Checks {
		if c.At != 0 {
			t.Fatal(c)
		}
	}
	r.offsitePartial, r.drillPartial = true, true
	check("overdue", "unknown", "unknown")
	r.Identity = ""
	check("unknown", "unknown", "unknown")
}

func TestOffsiteReceipts(t *testing.T) {
	code := `
from pathlib import Path
temp=tempfile.TemporaryDirectory()
ROOT=temp.name+'/drills'
folder=Path(temp.name)/'success'
folder.mkdir(mode=0o700)
keys=['a'*64,'b'*64]
def receipt(identities,end):
    path=folder/hashlib.sha256(json.dumps(identities).encode()).hexdigest()
    path.write_text(json.dumps(dict(keys=identities,end=end)))
    path.chmod(0o600)
receipt(keys,10)
receipt(keys[:1],20)
`
	body := strings.NewReplacer("'/var/lib/qishu-replication-success'", "folder", "info.st_uid == 0", "info.st_uid == os.geteuid()").Replace(drillBody + code + overviewBody)
	for _, test := range []struct {
		extra string
		bad   bool
	}{
		{"", false},
		{"tmp=folder/'.offsite-abcdabcdabcdabcdabcdabcdabcdabcd.tmp'; tmp.write_text('{'); tmp.chmod(0o600)", false},
		{"(folder/'.offsite-abcdabcdabcdabcdabcdabcdabcdabcd.tmp').symlink_to(next(folder.iterdir()))", true},
		{"receipt(keys,-1)", true},
		{"receipt(keys*2,10)", true},
		{"next(folder.iterdir()).write_text('{')", true},
		{`p=next(folder.iterdir()); p.write_text(json.dumps(dict(json.loads(p.read_text()),extra=1)))`, true},
		{`p=next(folder.iterdir()); p.write_text('{"end":1,'+p.read_text()[1:])`, true},
	} {
		bad := test.bad
		cmd := exec.Command("python3", "-I", "-c", "__name__='test'\n"+strings.Replace(body, "receipt(keys[:1],20)", "receipt(keys[:1],20)\n"+test.extra, 1))
		raw, err := cmd.CombinedOutput()
		var ev ProtectionEvidence
		if err != nil || json.Unmarshal(raw, &ev) != nil || ev.Partial != bad || ev.OffsitePartial != bad || ev.DrillPartial {
			t.Fatal(string(raw), err)
		}
		if bad && len(ev.Offsite) != 0 || !bad && (ev.Offsite[strings.Repeat("a", 64)] != 20 || ev.Offsite[strings.Repeat("b", 64)] != 10) {
			t.Fatal(ev)
		}
	}
}
