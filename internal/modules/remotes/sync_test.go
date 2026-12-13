package remotes

import (
	"os"
	"os/exec"
	"path/filepath"
	"qishu/internal/modules/tasks"
	"strings"
	"testing"
)

func TestPlanBoundary(t *testing.T) {
	q := Request{Action: "transfer", Name: "demo", Version: strings.Repeat("a", 64), AllowWake: true, Plan: Plan{Local: "/srv/qishu-sync/photos", Path: "album/photos", Mode: "sync", Direction: "upload"}}
	if !q.Valid() {
		t.Fatal("preview")
	}
	for _, p := range []string{"/", "/etc", "/srv/qishu-sync/..", "/srv/qishu-sync/a/b", "/srv/qishu-sync/.ssh"} {
		bad := q
		bad.Local = p
		if bad.Valid() {
			t.Fatal(p)
		}
	}
	for _, p := range []string{"", "../", "a/../../b", "/etc", "x:y", "a//b"} {
		bad := q
		bad.Path = p
		if bad.Valid() {
			t.Fatal(p)
		}
	}
	q.Confirmed = true
	q.Ticket = q.Version
	if q.Valid() {
		t.Fatal("missing authorization")
	}
	q.AuthorizedTarget = q.Target()
	if !q.Valid() {
		t.Fatal("confirmed")
	}
	q.Direction = "download"
	if q.Valid() {
		t.Fatal("reversed")
	}
	q.AuthorizedTarget = q.Target()
	q.Task = "qishu-demo.timer"
	q.Calendar = "daily"
	q.Window = "22:00-06:00"
	if !q.Valid() {
		t.Fatal("schedule")
	}
	q.AllowWake = false
	if q.Valid() {
		t.Fatal("no consent")
	}
}
func TestTaskLinks(t *testing.T) {
	m := Manager{dir: filepath.Join(t.TempDir(), "managed"), uid: uint32(os.Getuid())}
	for i, task := range []string{"qishu-one.timer", "qishu-two.timer"} {
		if !m.publish("demo", "[demo]\ntype = s3\nsecret_access_key = synthetic\n", i == 0) {
			t.Fatal("publish")
		}
		items, _, ok := m.inventory()
		if !ok || len(items["demo"].Tasks) != i || !m.links(items, "demo", task, true) {
			t.Fatal("register")
		}
	}
	if !m.publish("demo", "[demo]\ntype = s3\nsecret_access_key = rotated\n", false) {
		t.Fatal("rotate")
	}
	items, configs, ok := m.inventory()
	if !ok || len(items["demo"].Tasks) != 2 || !strings.Contains(configs["demo"], "rotated") || !m.Forget("qishu-two.timer") {
		t.Fatal("rotation")
	}
	items, _, ok = m.inventory()
	if !ok || strings.Join(items["demo"].Tasks, ",") != "qishu-one.timer" {
		t.Fatal("unlink")
	}
}
func TestWindowBeforeWake(t *testing.T) {
	code := strings.Split(runner, "if __name__")[0] + `
class Clock:
    @classmethod
    def now(cls):
        return datetime.time(23,0)
datetime.datetime=Clock
window(dict(window='22:00-06:00'))
try:
    prepare(dict(window='06:00-23:00'))
    raise AssertionError()
except SystemExit as e:
    assert str(e)=='outside_window'
`
	if e := exec.CommandContext(t.Context(), "python3", "-I", "-c", code).Run(); e != nil {
		t.Fatal(e)
	}
}

func TestIsolatedTransfer(t *testing.T) {
	binary := os.Getenv("QISHU_TEST_RCLONE")
	if binary == "" {
		t.Skip("set QISHU_TEST_RCLONE to an isolated Rclone binary")
	}
	code := strings.ReplaceAll(runner, "'/usr/bin/rclone'", "sys.argv[1]")
	code = strings.Split(code, "if __name__")[0] + `
import tempfile,contextlib,io,pathlib
with tempfile.TemporaryDirectory() as tmp:
    root=pathlib.Path(tmp)
    a,b=root/'a',root/'b'
    a.mkdir()
    b.mkdir()
    job=dict(local=str(a),name='demo',path=str(b),direction='upload',mode='copy')
    body=b'[demo]\ntype = local\n'
    def attempt(preview):
        with contextlib.redirect_stdout(io.StringIO()) as out:
            execute(job,body,'endpoint',preview)
        if preview:
            return json.loads(out.getvalue())
    (b/'keep').touch()
    try:
        attempt(False)
        raise AssertionError()
    except SystemExit as ex:
        assert str(ex)=='empty_source'
    (a/'new').write_text('source')
    (a/'old').write_text('longer')
    (b/'old').touch()
    plan=attempt(True)
    assert [plan[x] for x in ('added','overwritten','deleted')]==[1,1,0],plan
    job['identity']=plan['identity']
    attempt(False)
    assert (b/'keep').exists() and (b/'old').read_text()=='longer'
    job.update(direction='download',mode='sync')
    for n in range(1100):
        (a/str(n)).touch()
    def blocked(preview):
        try:
            attempt(preview)
            raise AssertionError()
        except ValueError:
            assert (a/'1099').exists()
    # 无 ID 的同路径非空替换必须在读写前阻断。
    blocked(True)
    b.rename(root/'prior')
    b.mkdir()
    (b/'substitute').touch()
    blocked(False)
    assert not (a/'substitute').exists()
    (b/'substitute').unlink()
    b.rmdir()
    (root/'prior').rename(b)
    # 本地后端仅提供文件操作，注入合成目录 ID 验证各次复核。
    native_run=subprocess.run
    def synthetic(cmd, **kwargs):
        fd=kwargs['pass_fds'][0]
        os.ftruncate(fd, 0)
        os.pwrite(fd,b'[demo]\ntype = local\n',0)
        p=native_run(cmd, **kwargs)
        if '--stat' in cmd:
            p.stdout=json.dumps(dict(json.loads(p.stdout),ID=next(ids,'original'))).encode()
        return p
    subprocess.run=synthetic
    body=b'[demo]\ntype = drive\n'
    job.pop('identity')
    ids=iter([''])
    blocked(True)
    plan=attempt(True)
    assert plan['deleted']==1100
    job['identity']=plan['identity']
    ids=iter(['changed'])
    blocked(False)
    ids=iter(['original','original','changed'])
    blocked(False)
    attempt(False)
    subprocess.run=native_run
    body=b'[demo]\ntype = local\n'
    job.pop('identity')
    assert len(list(a.iterdir()))==3 and (a/'keep').exists()
    job.update(direction='download',mode='copy')
    (a/'preserve').touch()
    (b/'download').touch()
    attempt(False)
    assert (a/'preserve').exists() and (a/'download').exists()
    job.update(direction='upload',mode='sync')
    (b/'extra').touch()
    attempt(False)
    assert not (b/'extra').exists()
    job['identity']=attempt(True)['identity']
    a.rename(root/'previous')
    a.mkdir()
    (a/'replaced').touch()
    try:
        attempt(False)
        raise AssertionError()
    except ValueError:
        pass
    import http.server,threading
    seen=[]
    class Denied(http.server.BaseHTTPRequestHandler):
        def log_message(self,*args):
            pass
        def do_PROPFIND(self):
            seen.append(self.headers.get('Authorization'))
            self.send_error(401)
    with http.server.HTTPServer(('127.0.0.1',0),Denied) as server:
        threading.Thread(target=server.serve_forever,daemon=True).start()
        job.pop('identity')
        job['path']='album'
        for value in [b'synthetic-first',b'synthetic-rotated']:
            hidden=subprocess.check_output([sys.argv[1],'obscure','-'],input=value)
            body=b'[demo]\ntype = webdav\nurl = http://127.0.0.1:%d/\nvendor = other\nuser = demo\npass = '%server.server_port+hidden
            try:
                attempt(False)
                raise AssertionError()
            except SystemExit as ex:
                assert str(ex)=='remote_or_io_failure'
            assert seen[-1]=='Basic '+base64.b64encode(b'demo:'+value).decode()
        server.shutdown()
`
	cmd := exec.CommandContext(t.Context(), "python3", "-I", "-c", code, binary)
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("%v %s", e, b)
	}
}

func TestExternalReference(t *testing.T) {
	m := Manager{dir: filepath.Join(t.TempDir(), "managed"), external: filepath.Join(t.TempDir(), "external"), uid: uint32(os.Getuid())}
	raw := "[demo]\ntype = box\ntoken = synthetic\n"
	if err := os.WriteFile(m.external, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	items, _, ok := m.inventory()
	if !ok || !m.links(items, "demo", "qishu-demo.timer", true) {
		t.Fatal("external only")
	}
	items, _, ok = m.inventory()
	if !ok || len(items["demo"].Tasks) != 1 || !m.Forget("qishu-demo.timer") {
		t.Fatal("external task")
	}
	if b, err := os.ReadFile(m.external); err != nil || string(b) != raw {
		t.Fatal("external changed")
	}
	code := strings.Split(runner, "if __name__")[0] + `
from types import SimpleNamespace as N
account=N(pw_name='qishu-sync',pw_gid=111,pw_uid=110,pw_shell='/usr/sbin/nologin')
pwd.getpwnam=lambda _:account
pwd.getpwuid=lambda _:account
pwd.getpwall=lambda:[account]
grp.getgrgid=lambda _:N(gr_name='qishu-sync',gr_mem=[])
assert sync_account()==account
for uid,gid in [(0,111),(110,0),(110,111)]:
    account.pw_uid,account.pw_gid=uid,gid
    if uid and gid:
        pwd.getpwall=lambda:[account,N(pw_uid=uid,pw_gid=gid)]
    try:
        sync_account()
        raise AssertionError()
    except ValueError:
        pass
token=b'{"access_token":"synthetic","token_type":"Bearer","expiry":"2099-01-01T00:00:00Z","refresh_token":"demo"}'
raw=b'[other]\ntype = local\n[demo]\ntype = box\ntoken = '+token+b'\n'
for provider in (b'box',b'drive',b'dropbox'):
    body=external_config(raw.replace(b'box',provider),'demo')
    assert body.startswith(b'[demo]\ntype = '+provider+b'\n') and b'other' not in body
for bad in (raw+b'command = false',raw+b'token = '+token,raw+b'[demo]',raw.replace(b'box',b'local'),raw+b'root_folder_id = unsafe'):
    try:
        external_config(bad,'demo')
        raise AssertionError()
    except ValueError:
        pass
`
	if b, e := exec.CommandContext(t.Context(), "python3", "-I", "-c", code).CombinedOutput(); e != nil {
		t.Fatalf("%v %s", e, b)
	}
}

func TestManualAndScheduledEntry(t *testing.T) {
	j := job{Name: "demo", External: true, Plan: Plan{Local: "/srv/qishu-sync/photos", Path: "album", Direction: "download", Mode: "sync"}, Snapshot: "preview", Identity: []byte(`["test-id"]`)}
	// 在读系统账户前替换准备步骤，以真实解释器检查两种入口的参数和失败退出码。
	stub := strings.Replace(runner, "    account = sync_account()", `    assert job["identity"]==["test-id"] and job["external"] and sys.argv[2]=="run"
    sys.exit("entry_"+job.get("snapshot","scheduled"))`, 1)
	args := manualArgs("qishu-cloud-test.service", j)
	if args[3] != "--" || args[4] != "/usr/bin/python3" || args[7] != runner || stub == runner {
		t.Fatal("manual arguments")
	}
	args[7] = stub
	script := scheduledScript(j)
	if len(script) > 32768 || !strings.HasPrefix(script, "# qishu-cloud demo\n") || !strings.Contains(script, runner) {
		t.Fatal("script")
	}
	for name, cmd := range map[string]*exec.Cmd{
		"preview":   exec.CommandContext(t.Context(), args[4], args[5:]...),
		"scheduled": exec.CommandContext(t.Context(), "/bin/sh", "-c", strings.Replace(script, runner, stub, 1)),
	} {
		if b, e := cmd.CombinedOutput(); e == nil || strings.TrimSpace(string(b)) != "entry_"+name {
			t.Fatalf("%v %s", e, b)
		}
	}
}

func TestUnverifiedDownloadNeverDeletes(t *testing.T) {
	code := strings.Split(runner, "if __name__")[0] + `
import tempfile
def fake(cmd, **kwargs):
    if '--stat' in cmd:
        result={'IsDir':True,'ID':next(ids)}
    elif 'lsjson' in cmd:
        result=[{'Path':'new','Size':2,'ModTime':'now'}]
        if not cmd[-1].startswith('demo:'):
            result.append({'Path':'old','Size':2,'ModTime':'now'})
    elif 'sync' in cmd:
        return subprocess.CompletedProcess(cmd,0,b'',b'{"skipped":"delete","object":"old"}')
    elif 'copy' in cmd or 'check' in cmd:
        result=None
    else:
        raise AssertionError('unexpected deletion')
    return subprocess.CompletedProcess(cmd,0,json.dumps(result).encode(),b'')
subprocess.run=fake
with tempfile.TemporaryDirectory() as path:
    job=dict(local=path,name='demo',path='folder',direction='download',mode='sync')
    for preview,provider,values in [(True,'webdav',['folder']),(True,'drive',['']),(False,'drive',['']),(False,'drive',['one','one','two'])]:
        ids=iter(values)
        try:
            execute(job,('[demo]\ntype = '+provider+'\n').encode(),'endpoint',preview)
            raise AssertionError()
        except ValueError:
            assert not list(ids)
`
	if b, e := exec.CommandContext(t.Context(), "python3", "-I", "-c", code).CombinedOutput(); e != nil {
		t.Fatalf("%v %s", e, b)
	}
}

func TestCloudScheduleIdentity(t *testing.T) {
	j := job{Name: "test", Plan: Plan{Task: "qishu-example.timer", Calendar: "daily", Local: "/srv/qishu-sync/test", Direction: "upload", Path: "photos", Mode: "copy"}}
	d := tasks.Draft{Name: j.Task, Script: scheduledScript(j)}
	if !CloudSchedule(d) {
		t.Fatal("missing cloud task")
	}
	d.Script += "changed"
	if CloudSchedule(d) {
		t.Fatal("changed template")
	}
}
