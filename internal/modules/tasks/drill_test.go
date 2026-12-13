package tasks

import (
	"os/exec"
	"testing"
)

func TestDrillGrant(t *testing.T) {
	p := Replication{Direction: "drill", Source: "vault/data", Target: "vault/data@s"}
	q := Request{Action: "previewDrill", Replication: &p, Owner: hash("drill"), AllowWake: true}
	if !q.ValidReplica() {
		t.Fatal("preview")
	}
	for _, target := range []string{"other@s", "vault/data", "vault/data@../a", "vault/data@s@x", "vault/data@s\n"} {
		bad := p
		bad.Target = target
		if bad.Valid() {
			t.Fatal(target)
		}
	}
	q.Action = "previewReplication"
	if q.ValidReplica() {
		t.Fatal("action mismatch")
	}
	q.Action = "scheduleDrill"
	q.Confirmed = true
	q.Draft = Draft{Calendar: "daily", Success: "qishu-next.timer", Revision: "ticket"}
	if q.ValidReplica() {
		t.Fatal("missing target confirmation")
	}
	q.AuthorizedTarget = p.Target
	if !q.ValidReplica() {
		t.Fatal("schedule")
	}
	issueReplica(q.Owner, "spec", "id")
	if Edit(t.Context(), Request{Action: "cancelDrill", Owner: q.Owner}).Code != "ok" || takeReplica(q.Owner).ticket != "" {
		t.Fatal("cancel")
	}
	if !manualReplicaUnit.MatchString("qishu-drill_0123456789abcdef0123_123456789abc.service") {
		t.Fatal("manual alert")
	}
	timer := Draft{Name: "qishu-drill_" + hash(p.Target)[:20] + ".timer", Script: replicaMarker + "drill\n" + drillBody, User: "root", Success: q.Draft.Success}
	if !ValidName.MatchString(timer.Name) || !timer.validPolicy() || !replicaEdit.permits(Draft{}, timer) || ordinaryEdit.permits(timer, Draft{}) || ordinaryEdit.permits(Draft{}, timer) {
		t.Fatal("drill ownership")
	}
	if len(drillBody) > 30000 {
		t.Fatal("script too large")
	}
}

func TestDrillIsolationAndEvidence(t *testing.T) {
	// 不访问宿主挂载、特权目录或真实池，保留文件抽样与证据落盘路径。
	code := `
import io
from unittest.mock import patch
from pathlib import Path

os.environ['INVOCATION_ID']='a'*32
config=dict(window='')
dataset='vault/data'
pool='vault'
point=dataset+'@snapshot'
rows=[[pool,'1','1'],[dataset,'2','2'],[point,'3','3']]
config['anchor']=digest(rows)
calls=[]
fault=''
def native(args,**kw):
    global marker,clone_name_seen
    calls.append(args)
    if args[0]=='/usr/bin/mount':
        assert args[1:]==('--make-rprivate','/')
    elif args[1]=='list':
        name=args[-1]
        if '-d' in args:
            if fault=='uncertain': raise ValueError()
            return pool+('\n'+clone_name_seen if fault=='survived' else '')
        if name==pool:return 'vault\t1\t1'
        if name==dataset:return dataset+'\t2\t2\toff\t-'
        if name==point:return point+ ('\t4' if fault=='replace' or fault=='replaced_after' and any(c[1]=='program' for c in calls) else '\t3') +'\t3\toff'
        assert name.startswith('vault/qishu_drill_')
        return '\t'.join([name,'18446744073709551615','7',point,'on','noauto','legacy','off','off','off','off','off',marker])
    elif args[1]=='clone':
        assert args[-2]==point and 'readonly=on' in args and 'canmount=noauto' in args
        if fault=='existing': raise ValueError()
        clone_name_seen=args[-1]
        marker=args[-3].split('=')[1]
    elif args[1]=='program':
        assert args[-3:]==('-1','7',marker)
        for guard in ('createtxg','guid','origin','defer_destroy','children','bookmarks','snapshots','written','qishu:drill'):
            assert guard in kw['input']
        if fault=='dependency': raise ValueError()
    else: raise AssertionError(args)
    return ''
with tempfile.TemporaryDirectory() as tmp:
    ROOT=tmp+'/proof'
    path=ROOT+'/'+digest(point)
    src=Path(tmp)/'snapshot'
    dst=Path(tmp)/'clone'
    for tree in (src,dst):
        tree.mkdir()
        (tree/'link').symlink_to('../other')
        (tree/'sub').mkdir()
        (tree/'sub'/'file').write_bytes(b'original')
    mounted=lambda name:contextlib.nullcontext(str(src if name==point else dst))
    real_stat=os.fstat
    def fake_stat(fd):
        v=list(real_stat(fd))
        v[4]=0
        return os.stat_result(v)
    def attempt():
        calls.clear()
        ok=run()
        os.close(lock)
        record=last_record()
        assert ok==(record['status']=='verified')
        return record
    with patch.object(os,'unshare',create=True),patch.object(os,'CLONE_NEWNS',1,create=True),patch.object(os,'fstat',fake_stat),patch.object(subprocess,'check_output',native):
        rec=attempt()
        assert rec['samples']==1 and rec['integrity']=='verified' and not rec['leftover']
        assert rec['actual']==rec['reference']
        def reject(raw):
            Path(path).write_text(raw)
            try: last_record()
            except (ValueError, KeyError, TypeError): return
            raise AssertionError(raw)
        wrong=[[pool,'1','1'],[dataset,'2','2'],[dataset+'@other','3','3']]
        for fields in (dict(version=True), dict(samples=True), dict(at=rec['end']+1),
                       dict(end=rec['at']-1),dict(actual='z'*64,reference='z'*64),
                       dict(identity=wrong,anchor=digest(wrong)),dict(anchor='0'*64),
                       dict(clone=[rec['clone'][0],'3','4']),dict(clone=[rec['clone'][0],'4','3']),
                       dict(marker='wrong'),dict(invocation=''),dict(previous=['vault/existing']),
                       dict(leftover=rec['clone'][0]),dict(status='failed'),dict(readable=1),
                       dict(integrity='none',samples=0),dict(extra=True)):
            reject(json.dumps({**rec,**fields}))
        reject('{"status":"failed",'+json.dumps(rec)[1:])
        for key in ('marker','clone','end','actual','reference','identity'):
            reject(json.dumps({k:v for k,v in rec.items() if k!=key}))
        Path(path).write_text(json.dumps(rec))
        (dst/'sub'/'file').write_bytes(b'damaged')
        rec=attempt()
        assert rec['status']=='failed' and rec['integrity']=='mismatch' and any(c[1]=='program' for c in calls)
        assert (src/'sub'/'file').read_bytes()==b'original'
        for tree in (src,dst): (tree/'sub'/'file').unlink()
        rec=attempt()
        assert rec['integrity']=='none' and rec['readable']
        for fault in ('survived','uncertain','replaced_after'):
            rec=attempt()
            assert rec['status']=='failed' and rec['leftover']==rec['clone'][0]
            reject(json.dumps({**rec,'leftover':'vault/not-owned'}))
            reject(json.dumps({**rec,'samples':9}))
            Path(path).write_text(json.dumps(rec))
        fault='dependency'
        rec=attempt()
        assert rec['status']=='failed' and rec['leftover']
        fault='existing'
        other=attempt()
        assert rec['leftover'] in other['previous'] and not any(c[1]=='program' for c in calls)
        fault='replace'
        out=io.StringIO()
        calls.clear()
        with contextlib.redirect_stdout(out):preview(True)
        assert not json.loads(out.getvalue())['drill']['current'] and all(c[1]=='list' for c in calls)
        assert attempt()['status']=='failed' and all(c[1]=='list' for c in calls)
        from unittest.mock import Mock
        directory=Mock(name='dir')
        directory.stat.return_value.st_mode=stat.S_IFDIR
        leaf=Mock(name='symlink')
        leaf.stat.return_value.st_mode=stat.S_IFLNK
        def entries(folder):
            return contextlib.nullcontext(iter([directory, leaf] if folder=='root' else [leaf]*5000))
        with patch.object(os,'scandir',entries):
            samples('root')
            assert leaf.stat.call_count==4095
            with patch.dict(globals(),check_window=Mock(side_effect=[None,None,OutsideWindow()])):
                try: samples('root')
                except OutsideWindow: pass
                else: raise AssertionError()
            assert directory.stat.call_count==1
        config['window']='22:00-06:00'
        time.strftime=lambda fmt:'12:00'
        assert attempt()['status']=='outside_window' and not calls
`
	cmd := exec.Command("python3", "-I", "-c", "__name__='test'\n"+drillBody+code)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}
