package tasks

import (
	"os/exec"
	"strings"
	"testing"
)

func TestSmartPlanBoundary(t *testing.T) {
	id := hash("naa.test")
	p := SmartPlan{Targets: []string{id}, Test: "short"}
	d := Draft{Name: "qishu-smart_home.timer", User: "root", Calendar: "daily"}
	d.Script = p.script(d.Name)
	if parseSmart(d) == nil || !smartEdit.permits(Draft{}, d) || ordinaryEdit.permits(d, Draft{}) || ordinaryEdit.permits(Draft{}, d) {
		t.Fatal("ownership")
	}
	legacy := d
	before, rest, _ := strings.Cut(d.Script, "        if not running and 'attempt' not in row:")
	_, after, _ := strings.Cut(rest, "        return ('running'")
	legacy.Script = strings.Replace(before+"        return ('running'"+after, "size=len(plan['targets']), ", "", 1)
	if !smartEdit.permits(legacy, d) || parseSmart(legacy) == nil {
		t.Fatal("legacy plan")
	}
	foreign := d
	foreign.Script += "echo changed"
	if smartEdit.permits(foreign, d) || smartEdit.permits(d, foreign) {
		t.Fatal("changed template")
	}
	for _, bad := range []SmartPlan{{Test: "short"}, {Targets: []string{id, id}, Test: "short"}, {Targets: []string{id}, Test: "other"}, {Targets: []string{"'\n"}, Test: "long"}} {
		if bad.valid() {
			t.Fatal(bad)
		}
	}
	q := Request{Action: "saveSmart", Smart: &p, Confirmed: true, Draft: Draft{Name: d.Name, Calendar: d.Calendar}}
	if Edit(t.Context(), q).Code != "invalid" {
		t.Fatal("missing root confirmation")
	}
	q.AuthorizedTarget = d.Name
	q.Draft.Script = "untrusted"
	if Edit(t.Context(), q).Code != "invalid" {
		t.Fatal("script accepted")
	}
	rows := snapshot("native", []Task{{Name: d.Name, Owner: "managed", Active: "active", NextState: "known", Next: 123}}, false, 122)
	if len(rows.Upcoming) != 1 || len(snapshot("native", rows.Items, false, 123).Upcoming) != 0 {
		t.Fatal(rows)
	}
	if strings.Contains(d.Script, "/usr/bin/qishu") || !strings.Contains(d.Script, "python3 -I") {
		t.Fatal("panel dependency")
	}
}

func TestIndependentSmart(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "python3", "-I", "-c", `
import runpy, tempfile, threading, os
m=runpy.run_path("smart.py")
scope=m["execute"].__globals__
plan=dict(targets=['a','b','c'],test='short',skip=True,parallel=False)
def forbidden(*args):
    raise AssertionError(args)
for mode,expected in [((3,b'Device is in STANDBY mode, exit(3)'),'sleeping'),((5,b''),'powerUnknown'),((0,b''),'powerUnknown')]:
    calls=[]
    def power(*args):
        calls.append(args)
        return mode
    assert m['check'](power,'sat',plan,forbidden,{})==expected
    assert calls==[('-n','idle,3,5')]
assert m['check'](forbidden,'nvme',plan,forbidden,{})=='powerUnknown'
plan['skip']=False
def status(value, supported=True):
    return 0,m['json'].dumps(dict(ata_smart_data=dict(capabilities=dict(self_tests_supported=supported),self_test=dict(status=dict(value=value)))))
plan['skip']=True
for mode,expected in [((3,b'{"power_mode":{"name":"STANDBY"}}'),'sleeping'),((3,b'{"smartctl":{"messages":[{"string":"Device is in SLEEP mode, exit(3)"}]}}'),'sleeping'),((5,b''),'powerUnknown'),((3,b'{}'),'powerUnknown')]:
    for steps in [[mode],[status(0),mode]]:
        row={}
        def race(*args):
            if 'idle,3,5' in args: return 0,b'Device is in ACTIVE or IDLE mode'
            assert 'standby,3,5' in args
            return steps.pop(0)
        assert m['check'](race,'sat',plan,lambda:True,row)==expected
        assert not steps and 'attempt' not in row
plan['skip']=False
for responses,current,expected in [([status(245)],True,'running'),([status(0,False)],True,'unsupported'),([status(0)],False,'changed'),([status(0),(0,b''),status(248)],True,'started'),([status(0),(0,b''),status(0)],True,'unknown'),([status(0),(4,b'')],True,'startFailed')]:
    assert m['check'](lambda *args:responses.pop(0),'sat',plan,lambda:current,{})==expected
    assert not responses
old=m['json'].loads(status(0)[1])
old['ata_smart_self_test_log']={'standard':{'table':[{'type':{'value':1},'status':{'value':0},'lifetime_hours':45}]}}
steps=[(0,m['json'].dumps(old)),(0,b''),status(245)]
row={}
assert m['check'](lambda *args:steps.pop(0),'sat',plan,lambda:True,row)=='started'
assert row['prior']==[[1,0,45]]
with tempfile.TemporaryDirectory() as tmp:
    root=scope['ROOT']=m['Path'](tmp)
    def disk(name,id):
        base=root/name
        (base/'device').mkdir(parents=True)
        (base/'device/wwid').write_text(id)
        (base/'diskseq').write_text('12')
        (base/'dev').write_text('8:1')
    disk('sda','naa.original')
    id=m['hashlib'].sha256(b'naa.original').hexdigest()
    (root/'sda').rename(root/'sdb')
    disk('sda','naa.other')
    assert m['resolve'](id)[0].name=='sdb'
    disk('sdc','naa.original')
    assert m['resolve'](id) is None
    (root/'sdb/device/wwid').unlink()
    (root/'sdc/device/wwid').unlink()
    assert m['resolve'](id) is None
clock=[0]
rows=[]
barrier=threading.Barrier(3,timeout=2)
def probe(id,plan,row):
    row['clock']=clock[0]
    if plan['parallel']: barrier.wait()
    if id=='a': raise OSError()
    return 'sleeping' if id=='b' else 'started'
scope['probe']=probe
for parallel in [False,True]:
    plan['parallel']=parallel
    rows.clear()
    clock[0]=0
    assert m['execute']('qishu-smart_test.timer',plan,rows.append,lambda s:clock.__setitem__(0,clock[0]+s))==['unverified','sleeping','started']
    assert [r['clock'] for r in rows]==([0,0,0] if parallel else [0,60,120])
    assert len(set(r['run'] for r in rows))==1 and len(set(r['target'] for r in rows))==3
`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}
