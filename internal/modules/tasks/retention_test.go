package tasks

import (
	"os/exec"
	"strings"
	"testing"
)

func TestRetentionTemplate(t *testing.T) {
	for _, status := range []string{"snapshot_verified", "cleanup_verified", "cleanup_unknown"} {
		if redact(status) != status || redact(status+" private") != "[REDACTED]" {
			t.Fatal("unsafe journal")
		}
	}
	j := syntheticJob()
	for _, r := range []*Retention{{}, {Hours: -1}, {Yearly: 1000001}} {
		j.Retention = r
		if j.validWindow() {
			t.Fatal("invalid rule accepted")
		}
	}
	j.Retention = &Retention{Recent: 1, Hours: 24}
	d := Draft{Name: j.Timer, User: "root", Calendar: "daily", Script: j.script()}
	if parsed, ok := parseJob(d); !ok || *parsed.Retention != *j.Retention || parsed.ID != j.ID || len(d.Script) > 32768 {
		t.Fatal("schedule round trip")
	}
	d.Script = strings.Replace(d.Script, "sync.destroy", "sync.snapshot", 1)
	if _, ok := parseJob(d); ok {
		t.Fatal("modified script")
	}
	j.Decisions = []RetentionDecision{{Name: "tank@old"}}
	if j.validWindow() {
		t.Fatal("caller decisions")
	}
}

func TestRetentionStandalone(t *testing.T) {
	j := syntheticJob()
	j.Retention = &Retention{Recent: 1}
	driver := `
def forbidden(*a,**kw):
    raise AssertionError('native command')
subprocess.run = forbidden
job = json.loads(base64.b64decode(sys.argv[1]+'==='))
job.update(items=job['items'][:1],recursive=False)
rules = job['retention']
def stamp(value):
    return int(datetime.datetime.fromisoformat(value+'+00:00').timestamp())
now = stamp('2026-01-05T03:00')
dates = ['2026-01-05T03:00','2026-01-05T02:59','2026-01-05T02:00',
         '2026-01-04T23:59','2026-01-01T01:00','2025-12-31T00:00','2025-01-01T00:00','2024-01-01T00:00']
points = {i:('',str(10-i),'',stamp(d),'0','off','-') for i,d in enumerate(dates)}
for key,expected in dict(recent=[0,1],hours=[0,1,2],hourly=[0,1],daily=[0,3],
                         weekly=[0,3],monthly=[0,5],yearly=[0,5]).items():
    result = selection(dict(rules,**{key:2}),now,points)
    assert sorted(result)==expected,(key,result)
assert sorted(selection(dict(rules,hours=1,daily=2,monthly=2,yearly=3),now,points))==[0,1,2,3,5,7]
assert signed(str(2**64-1))=='-1'
from unittest.mock import patch
from types import SimpleNamespace
def root(info):
    return SimpleNamespace(st_uid=0,st_ino=info.st_ino,st_dev=info.st_dev,st_mode=info.st_mode,st_nlink=info.st_nlink)
real_stat,real_fstat,real_lstat = os.stat,os.fstat,os.lstat
with tempfile.TemporaryDirectory() as tmp:
    RECORDS,REPLICAS = tmp+'/records', tmp+'/replicas'
    os.mkdir(RECORDS,0o755)
    os.mkdir(REPLICAS,0o700)
    entries = {}
    for i,label in enumerate(['old','held','clone','defer','base','pending','other','manual','external','unknown','new'],10):
        entries[label]=[str(i),str(i),'a'*64,str(now+i),'1' if label=='held' else '0',
                        'on' if label=='defer' else 'off','tank/c' if label=='clone' else '-']
        if label in ('external','manual','unknown'):
            continue
        key=hashlib.sha256(('8:1:%d:%d'%(i,i)).encode()).hexdigest()
        with open(RECORDS+'/'+key,'x') as out:
            out.write(job['timer']+' '+('0'*64 if label=='other' else job['id']))
        os.chmod(RECORDS+'/'+key,0o644)
    state=dict(anchor='a'*64,base={'tank':dict(point='base',guid='14',dataset='90')},
               pending=dict(points={'tank':'15'},point='pending',done={}),active='tank')
    path=REPLICAS+'/'+'1'*64
    def write_state(value):
        with open(path,'w') as out:
            json.dump(value,out)
        os.chmod(path,0o600)
    fresh=('new',{'tank':('20','20','a'*64)})
    writes=[]
    def command(job,*args,data=None):
        global count
        if args[0].endswith('zpool'):
            return 0,False,'tank\t8\tONLINE\n'
        if args[1]=='get':
            return 0,False,'1\n'
        if args[1]=='program':
            writes.append(args)
            assert args[9:13]==('tank@old','10','tank@new','20') and data==DESTROY
            if scenario!='noeffect':
                del entries['old']
            return 0,False,''
        assert args[1]=='list'
        count+=1
        rows='tank\tfilesystem\t1\t1\t-\t1\t-\t-\t-\t-\n'
        for label,v in entries.items():
            copy=v.copy()
            if label=='old' and count==2 and scenario in ('guid','refs','clone'):
                copy[dict(guid=0,refs=4,clone=6)[scenario]]='99'
            if label=='new' and (scenario=='deferred' or scenario=='changed' and count==2):
                copy[5]='on'
            if label=='new' and scenario=='lost':
                continue
            rows+='tank@'+label+'\tsnapshot\t'+'\t'.join(copy)+'\t-\n'
        return 0,False,rows
    with patch('os.stat',side_effect=lambda *a,**kw:root(real_stat(*a,**kw))), patch('os.fstat',side_effect=lambda f:root(real_fstat(f))), patch('os.lstat',side_effect=lambda p:root(real_lstat(p))):
        scenario='preview'
        for size in [48,72]:
            state['nonce']='a'*size
            write_state(state)
            count=0
            rows=retain(job,None)
            reasons={r['name'].split('@')[1]:r['reason'] for r in rows}
            assert reasons==dict(old='expired',held='held',clone='clone',defer='deferred',base='baseline',
                                 pending='pending',other='other',manual='unverified',external='unverified',
                                 unknown='unverified',new='recent'),reasons
            assert not writes
            # 即使代次相同，另一策略的归属证据也不能授权删除。
            foreign=hashlib.sha256(b'8:1:10:10').hexdigest()
            with open(RECORDS+'/'+foreign,'w') as out:
                out.write('qishu-snap_foreign.timer '+job['id'])
            count=0
            preview={row['name']:row for row in retain(job,None)}
            assert preview['tank@old']['reason']=='other' and preview['tank@old']['action']!='delete'
            with open(RECORDS+'/'+foreign,'w') as out:
                out.write(job['timer']+' '+job['id'])
        entries['new'][5]='on'
        with patch.dict(entries,{k:entries[k] for k in ('old','new')},clear=True):
            preview={row['name']:row for row in retain(job,None)}
            assert preview['tank@new']['reason']=='deferred'
            assert preview['tank@old']['action']=='keep'
        entries['new'][5]='off'
        assert b'zfs.get_prop(a[7],"defer_destroy")=="off"' in DESTROY
        # 只有最后一个有效点时，延迟销毁的更新项不能挤占最近或周期名额。
        sample={'old':points[1],'deferred':(*points[0][:5],'on','-')}
        assert selection(dict(rules,recent=0,hourly=1),now,sample)=={'old':'last'}
        for size in [48,72]:
            state['nonce']='a'*size
            resume=['tank','90','c'*64]
            base=state['base']
            pending=state['pending']
            complete=dict(pending,done={'tank':'90'})
            idle={k:v for k,v in state.items() if k!='active'}
            child='tank/child'
            recursive=dict(pending,points={'tank':'15',child:'21'},done={'tank':'90'},
                           resume=[child,'91','d'*64])
            batch=dict(state,active=child,pending=recursive,
                       base=dict(base,**{child:dict(point='base',guid='22',dataset='91')}))
            for good in [batch,dict(state,pending=dict(pending,resume=resume)),
                         dict(idle,pending=complete),
                         dict(idle,pending=dict(pending,point='base',points={'tank':'14'})),
                         dict(idle,pending=dict(pending,resume=resume)),
                         {k:v for k,v in idle.items() if k!='pending'},
                         {k:v for k,v in state.items() if k!='base'}]:
                write_state(good)
                assert retain(job,None)
            for bad in [dict(batch,active='tank'),dict(batch,pending=pending),
                        dict(state,pending=dict(pending,points={'tank':'15','zpool':'21'}),base=dict(base,zpool=dict(point='base',guid='22',dataset='91'))),
                        dict(batch,pending=dict(recursive,done={child:'91'})),
                        dict(batch,pending=dict(recursive,points={'tank':'15',child:'15'})),
                        dict(batch,base=dict(base,**{child:dict(point='other',guid='22',dataset='91')})),
                        dict(state,base={}),dict(state,active=None),dict(state,active='other'),
                        dict(state,pending=complete),dict(state,pending=dict(pending,points={'other':'15'})),
                        dict(state,pending=dict(pending,points={'tank':15})),
                        dict(state,pending=dict(pending,points={'tank':'14'})),
                        dict(idle,pending=dict(pending,point='base')),
                        dict(idle,pending=dict(pending,done={'tank':'91'})),
                        dict(idle,pending=dict(pending,done={'other':'90'})),
                        dict(idle,pending=dict(pending,done={'tank':90})),
                        dict(idle,pending=dict(pending,done=[])),
                        dict(idle,pending=dict(complete,resume=resume)),
                        dict(state,pending=dict(pending,extra=True)),
                        dict(state,base={'tank':dict(base['tank'],point='@')}),
                        dict(state,base={'tank':dict(base['tank'],dataset=90)}),
                        *[dict(state,pending=dict(pending,resume=value)) for value in
                          [None,{},[],['other','90','a'*64],['tank',90,'a'*64],
                           ['tank','91','a'*64],['tank','90','bad']]]]:
                write_state(bad)
                for mode in (None,fresh):
                    try:
                        retain(job,mode)
                        raise AssertionError(bad)
                    except (ValueError,TypeError,KeyError):
                        pass
                assert not writes
        for scenario in ('lost','deferred','changed','guid','refs','clone','corrupt','noeffect','ok'):
            count=0
            writes.clear()
            write_state({} if scenario=='corrupt' else state)
            try:
                retain(job,fresh)
                assert scenario=='ok'
            except (ValueError,KeyError):
                assert scenario!='ok',scenario
            assert len(writes)==int(scenario in ('noeffect','ok')),scenario
        assert len(entries)==10 and 'old' not in entries
# 只有创建、回读及证据发布均成功后才会进入清理。
with patch('__main__.inventory') as inv, patch('__main__.command',return_value=(0,False,'')), patch('__main__.publish') as save, patch('__main__.retain') as clean, patch('secrets.token_hex',return_value='a'*64):
    inv.side_effect=[{}, {}, {},fresh[1], {},fresh[1], {},fresh[1]]
    assert run(job)==23 and not clean.called
    save.side_effect=OSError()
    assert run(job)==23 and not clean.called
    save.side_effect=None
    clean.side_effect=TimeoutError()
    assert run(job)==24 and clean.call_count==1
    clean.side_effect=None
    assert run(job)==0 and clean.call_count==2
sys.exit(0)
`
	script := strings.Replace(j.script(), "if __name__ == '__main__':", driver+"\nif __name__ == '__main__':", 1)
	if !strings.Contains(script, driver) {
		t.Fatal("missing isolation")
	}
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-s")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
