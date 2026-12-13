package tasks

import (
	"os/exec"
	"strings"
	"testing"

	"qishu/internal/modules/zfs"
)

func syntheticJob() snapshotJob {
	return snapshotJob{SnapshotSchedule: SnapshotSchedule{
		Dataset: "tank", Recursive: true, Start: "23:30", End: "03:10", PoolID: "8",
		Items: []zfs.SnapshotTarget{{Dataset: "tank", Kind: "filesystem", ID: "1", State: "pending"}, {Dataset: "tank/a b", Kind: "volume", ID: "2", State: "pending"}},
	}, Timer: "qishu-snap_demo.timer", ID: hash("synthetic")}
}

func TestScheduleBoundary(t *testing.T) {
	j := syntheticJob()
	d := Draft{Name: j.Timer, User: "root", Script: j.script(), Calendar: "daily", Success: "qishu-after.timer"}
	if parsed, ok := parseJob(d); !ok || parsed.ID != j.ID || parsed.Items[1].Dataset != "tank/a b" {
		t.Fatal("open")
	}
	if !strings.Contains(d.commands("%d/script"), "ExecStartPost=+"+postStart+"qishu-after.service") || strings.Contains(d.Script, "/bin/qishu") {
		t.Fatal("independence")
	}
	for _, mutate := range []func(*Draft){
		func(d *Draft) { d.Script += "exit 0\n" }, func(d *Draft) { d.Name = "qishu-snap_other.timer" }, func(d *Draft) { d.User = "other" }, func(d *Draft) { d.Retries = 1 },
	} {
		bad := d
		mutate(&bad)
		if _, ok := parseJob(bad); ok {
			t.Fatal("untrusted job")
		}
	}
	q := Request{Action: "saveSchedule", Owner: hash("session"), AuthorizedTarget: j.Timer, Confirmed: true, Version: hash("ticket"), Draft: Draft{Name: j.Timer, Calendar: "daily"}, Schedule: &j.SnapshotSchedule}
	for _, mutate := range []func(*Request){
		func(q *Request) { q.Confirmed = false }, func(q *Request) { q.AuthorizedTarget = "" }, func(q *Request) { q.Owner = "" }, func(q *Request) { q.AllowWake = true }, func(q *Request) { q.Version = "" }, func(q *Request) { q.Draft.Script = "exit 0" }, func(q *Request) { q.Action = "save" }, func(q *Request) { q.Action = "previewSchedule" }, func(q *Request) { q.Schedule = &SnapshotSchedule{Start: "24:00", End: "02:00"} },
	} {
		bad := q
		mutate(&bad)
		if Edit(t.Context(), bad).Code != "invalid" {
			t.Fatal("accepted invalid request")
		}
	}
}

// 通过实际 Shell 入口加载生成的脚本，替换主机命令和证据目录，禁用真实进程调用。
func TestStandaloneSchedule(t *testing.T) {
	j := syntheticJob()
	driver := `
from unittest.mock import patch
job = json.loads(base64.b64decode(sys.argv[1]+'==='))
assert window(job,'23:30') and window(job,'00:00') and not window(job,'03:10')
assert not window(job,'13:00')
def forbidden(*args,**kw):
    raise AssertionError('native call')
subprocess.run = forbidden
with patch('__main__.window',return_value=False):
    assert run(job) == 20
real_publish=publish
for scenario,expected in [('ok',0),('single',0),('pool',21),('replace',21),('expand',21),('conflict',21),('failed',22),('partial',23),('txg',23),('marker',23),('timeout',23),('read',23),('record',23)]:
    writes=[]
    records=[]
    job['recursive']=scenario!='single'
    job['items']=job['items'][:1] if scenario=='single' else json.loads(base64.b64decode(sys.argv[1]+'==='))['items']
    def command(job,*args):
        if args[0]=='/usr/sbin/zpool':
            return 0,False,'tank\t'+('9' if scenario=='pool' else '8')+'\tONLINE\n'
        if args[1]=='snapshot':
            writes.append(args)
            assert args[2]=='-o' and args[3].startswith('org.qishu:operation=')
            assert [s.split('@')[0] for s in args[4:]]==[i['dataset'] for i in job['items']]
            if scenario=='timeout':
                raise subprocess.TimeoutExpired('synthetic',1)
            return int(scenario=='failed'),False,''
        rows='tank\tfilesystem\t1\t1\t-\ntank/a b\tvolume\t2\t1\t-\n'
        if scenario=='replace':
            rows=rows.replace('volume\t2','volume\t3')
        if scenario=='expand':
            rows+='tank/c\tfilesystem\t3\t1\t-\n'
        if scenario=='conflict':
            rows+='tank@auto-'+job['id'][:16]+'-20260101-000000\tsnapshot\t90\t2\t-\n'
        if writes and scenario!='failed':
            if scenario=='read':
                raise ValueError()
            for i,name in enumerate(writes[0][4:]):
                if scenario=='partial' and i:
                    break
                tag='-' if scenario=='marker' else writes[0][3].split('=')[1]
                rows+=name+'\tsnapshot\t'+str(30+i)+'\t'+str(5+(i if scenario=='txg' else 0))+'\t'+tag+'\n'
        return 0,False,rows
    def publish(job,keys):
        if scenario=='record':
            raise OSError()
        records.extend(keys)
    with patch('datetime.datetime') as clock:
        clock.now.return_value.strftime.return_value='-20260101-000000'
        result=run(job)
    assert result==expected,(scenario,result)
    assert len(writes)==int(expected!=21),scenario
    assert len(records)==(len(job['items']) if expected==0 else 0),scenario
    if records:
        assert records[0]==hashlib.sha256(b'8:1:30:5').hexdigest()
        with tempfile.TemporaryDirectory() as path:
            RECORDS=path
            with patch('os.lstat',return_value=type('Stat',(),{'st_mode':0o40755,'st_uid':0})):
                real_publish(job,records)
                try:
                    real_publish(job,records)
                    raise AssertionError()
                except FileExistsError:
                    pass
            assert open(path+'/'+records[0]).read()==job['timer']+' '+job['id']
sys.exit(0)
`
	script := strings.Replace(j.script(), "if __name__ == '__main__':", driver+"\nif __name__ == '__main__':", 1)
	if !strings.Contains(script, driver) {
		t.Fatal("missing test isolation")
	}
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-s")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestScheduleEditSource(t *testing.T) {
	job := syntheticJob()
	managed := Draft{Name: job.Timer, Script: job.script()}
	ordinary := Draft{Name: job.Timer, Script: "echo ordinary"}
	cloud := Draft{Script: "# qishu-cloud example"}
	if !ordinaryEdit.permits(ordinary, ordinary) || !scheduleEdit.permits(Draft{}, managed) || !scheduleEdit.permits(managed, managed) || !cloudEdit.permits(cloud, cloud) {
		t.Fatal("legitimate edit blocked")
	}
	for _, source := range []editSource{ordinaryEdit, cloudEdit} {
		if source.permits(managed, ordinary) || source.permits(ordinary, managed) || source.permits(Draft{}, managed) || source.permits(managed, managed) {
			t.Fatal("schedule edit or restore bypass")
		}
	}
	if scheduleEdit.permits(cloud, managed) || ordinaryEdit.permits(ordinary, cloud) {
		t.Fatal("cloud policy bypass")
	}
}
