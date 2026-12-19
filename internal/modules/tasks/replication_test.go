package tasks

import (
	"os/exec"
	"testing"
	"time"
)

func TestReplicationBoundary(t *testing.T) {
	p := Replication{Source: "tank/data", Target: "backup/copy", Window: "22:00-06:00"}
	q := Request{Owner: hash("owner"), Replication: &p, Action: "scheduleReplication", Confirmed: true, AuthorizedTarget: p.Target, Draft: Draft{Calendar: "daily", Revision: "ticket"}}
	if !q.ValidReplica() {
		t.Fatal("schedule rejected")
	}
	for _, target := range []string{"tank/copy", "backup", "backup/../data", "backup/a@b", "backup/a;id", "backup/a\n"} {
		bad := p
		bad.Target = target
		if bad.Valid() {
			t.Fatal(target)
		}
	}
	for _, edit := range []func(*Request){
		func(r *Request) { r.Draft.Script = "true" },
		func(r *Request) { r.Confirmed = false },
		func(r *Request) { r.AuthorizedTarget = "backup/other" },
		func(r *Request) { r.Owner = "" },
		func(r *Request) { r.Action = "save" },
	} {
		bad := q
		edit(&bad)
		if bad.ValidReplica() {
			t.Fatal(bad)
		}
	}
	ticket := issueReplica("owner", "spec", "point")
	if takeReplica("other").ticket != "" || takeReplica("owner").ticket != ticket || takeReplica("owner").ticket != "" {
		t.Fatal("session or replay")
	}
	replicaTickets["expired"] = replicaGrant{ticket: "expired", expires: time.Now().Add(-time.Minute)}
	if takeReplica("expired").ticket != "" {
		t.Fatal("expired")
	}
}

func TestReplicationEvidence(t *testing.T) {
	// 不允许测试读写主机池。所有原生查询在进程内替换。
	code := `
config = dict(source='a/data', target='b/copy', recursive=True, window='')
subprocess.check_output=lambda args, **kw: '1' if args[-1]=='a' else '2'
src={'a/data':['10','filesystem','-'],'a/data/v':['11','volume','-']}
dst={'b':['20','filesystem','-']}
inventory=lambda root, recursive: src if root=='a/data' else dst
points={'a/data':{'s':['100','9']},'a/data/v':{'s':['101','9']}}
snapshots=lambda name: points[name]
command=lambda *args:'0'
from unittest.mock import MagicMock
checks=[]
real_window=window
window=lambda rule:checks.append(rule)
plan=scan({})
assert len(checks)==2
window=real_window
subprocess.Popen=MagicMock()
subprocess.Popen.return_value.__enter__.return_value.wait.return_value=1
writes=[]
save=lambda s:writes.append(dict(s))
pending=dict(anchor=plan['anchor'], pending=dict(point='s',done={}))
def failed_transfer():
    try: transfer(plan['items'][0], pending)
    except (RuntimeError,ValueError,StopIteration): return
    raise AssertionError('unexpected success')
failed_transfer()
assert 'active' not in writes[-1] and writes[-1]['pending']['point']=='s'
dst['b/copy']=['33','filesystem','-']
points['b/copy']={'s':['100','20']}
failed_transfer()
assert writes[-1]['active']=='a/data'
del dst['b/copy']
assert [i['mode'] for i in plan['items']]==['full','full']
def blocked(state):
    try: scan(state)
    except (KeyError, ValueError, StopIteration): return
    raise AssertionError('unsafe plan')
state={'anchor':plan['anchor'],'base':{}}
for n, item in enumerate(plan['items']):
    target=item['target']
    dst[target]=[str(30+n),src[item['source']][1],'-']
    points[target]={'s':[item['guid'],'15']}
    blocked({})
    state['base'][item['source']]=dict(dataset=str(30+n),guid=item['guid'],point='s')
assert all(i['mode']=='verified' for i in scan(state)['items'])
points['a/data']['next']=['110','10']
blocked(state)
points['a/data/v']['next']=['111','11']
blocked(state)
points['a/data/v']['next'][1]='10'
assert all(i['mode']=='incremental' for i in scan(state)['items'])
dst['b/copy'][0]='99'
blocked(state)
dst['b/copy'][0]='30'
dst['b/copy'][2]='untrusted'
blocked(state)
dst['b/copy'][2]='-'
points['b/copy']['s'][0]='999'
blocked(state)
del dst['b/copy/v']
blocked(state)
time.strftime=lambda fmt:'12:00'
try: window('22:00-06:00')
except RuntimeError: pass
else: raise AssertionError('window')
window('10:00-14:00')
`
	cmd := exec.Command("python3", "-I", "-c", "__name__='test'\n"+replicationBody+code)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

func TestReplicaFailureEvidence(t *testing.T) {
	m := map[string]any{"_PID": "1", "MESSAGE_ID": "d9b373ed55a64feb8242e02dbe79a49c", "UNIT": "qishu-replica_0123456789abcdef0123_123456789abc.service", "INVOCATION_ID": "0123456789abcdef0123456789abcdef", "__REALTIME_TIMESTAMP": "1000000"}
	e, ok := replicaFailure(m)
	if !ok || e.Runs[0].End != 1000 || e.Runs[0].Result != "failed" {
		t.Fatal(e)
	}
	for key, bad := range map[string]string{"_PID": "2", "MESSAGE_ID": "7d4958e842da4a758f6c1cdc7b36dcc5", "UNIT": "qishu-replica_0123456789abcdef0123.service", "INVOCATION_ID": "", "__REALTIME_TIMESTAMP": "0"} {
		old := m[key]
		m[key] = bad
		if _, ok := replicaFailure(m); ok {
			t.Fatal(key)
		}
		m[key] = old
	}
}
func TestReplicaPolicy(t *testing.T) {
	d := Draft{Script: replicaMarker + "local\nexec job"}
	for _, source := range []editSource{ordinaryEdit, scheduleEdit, cloudEdit} {
		if source.permits(d, Draft{}) || source.permits(Draft{}, d) {
			t.Fatal(source)
		}
	}
	if !replicaEdit.permits(Draft{}, d) {
		t.Fatal("dedicated editor blocked")
	}
}

func TestReplicaListAndEditBoundary(t *testing.T) {
	q := Request{Owner: hash("session"), Action: "listReplication"}
	if !q.IsReplica() || !q.ValidReplica() || q.ReplicaChange() {
		t.Fatal("list boundary")
	}
	q.Version = hash("version")
	if q.ValidReplica() {
		t.Fatal("list accepts version")
	}
	p := Replication{Source: "remote/a", Target: "local/b", Peer: "vault", Direction: "pull"}
	task := ReplicaTask{Replication: p, Version: q.Version}
	q.Action = "previewReplication"
	q.Replication = &p
	if q.ValidReplica() {
		t.Fatal("manual edit")
	}
	q.Draft.Calendar = "daily"
	p.Window = "01:00-04:00"
	if !q.ValidReplica() || !task.matches(p, q.Version) || task.matches(p, hash("changed")) {
		t.Fatal("edit binding")
	}
	for _, change := range []func(*Replication){
		func(p *Replication) { p.Source = "remote/b" },
		func(p *Replication) { p.Target = "local/a" },
		func(p *Replication) { p.Recursive = true },
		func(p *Replication) { p.Direction = "push" },
		func(p *Replication) { p.Peer = "other" },
	} {
		next := p
		change(&next)
		if task.matches(next, q.Version) {
			t.Fatal("scope changed")
		}
	}
}
