package tasks

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

func TestScrubBoundary(t *testing.T) {
	d := Draft{Revision: "revision", Calendar: "monthly"}
	q := Request{AllowWake: true, Action: "scheduleScrub", Pool: "tank", Confirmed: true, AuthorizedTarget: "tank", Draft: d}
	if !validScrub(q) {
		t.Fatal("schedule")
	}
	for _, mutate := range []func(*Request){
		func(q *Request) { q.AllowWake = false },
		func(q *Request) { q.Pool = "tank;exit" },
		func(q *Request) { q.AuthorizedTarget = "other" },
		func(q *Request) { q.Confirmed = false },
		func(q *Request) { q.Draft.Script = "exit" },
		func(q *Request) { q.Draft.User = "root" },
		func(q *Request) { q.Version = "r" },
		func(q *Request) { q.Draft.Revision = "" },
		func(q *Request) { q.Action = "startScrub" },
	} {
		v := q
		mutate(&v)
		if Edit(t.Context(), v).Code != "invalid" {
			t.Fatal(v)
		}
	}
	for unit, want := range map[string]bool{"qishu-scrub_untrusted.timer": true, "qishu-scrub_0123456789abcdefabcd.timer": true, "zfs-scrub-monthly@tank.timer": true, "zfs-scrub-weekly@else.timer": false, "zfs-scrub-monthly@.timer": false, "e2scrub_all.timer": false, "xfs_scrub_all.timer": true, "custom-scrub.timer": true, "zfs-scrub@a\\x2db.timer": true} {
		if externalScrub(Task{Name: unit}, "tank") != want {
			t.Fatal(unit)
		}
	}
	if strings.Contains(scrubScript("tank", "42", "timer"), "qishu helper") {
		t.Fatal("panel dependency")
	}
}

func TestScrubWakeConsent(t *testing.T) {
	for _, action := range []string{"previewScrub", "inspectScrub"} {
		q := Request{Action: action, Pool: "tank", Draft: Draft{Revision: "rev"}}
		if Edit(t.Context(), q).Code != "invalid" {
			t.Fatal(action)
		}
		q.AllowWake = true
		if !validScrub(q) {
			t.Fatal(action)
		}
	}
}

// 使用真实任务渲染结果，但替换所有主机读取与最终执行，不接触宿主单元或池。
func TestScrubIndependentGuard(t *testing.T) {
	files := map[string]string{}
	build := func(pool, guid string) Draft {
		timer := scrubTimer(guid)
		d := Draft{Name: timer, Calendar: "monthly", User: "root", Script: scrubScript(pool, guid, timer)}
		for path, content := range d.render("0:0") {
			files[path] = content
		}
		files[d.path()] = d.Script
		return d
	}
	own := build("tank", "42")
	other := build("archive", "43")
	if !otherScrub(other, "tank", "42") || otherScrub(own, "tank", "42") || otherScrub(other, "archive", "42") || otherScrub(other, "tank", "43") {
		t.Fatal("pool binding")
	}
	bad := other
	bad.Script += "exit 0"
	if otherScrub(bad, "tank", "42") {
		t.Fatal("changed script")
	}
	bad = other
	bad.Name = scrubTimer("44")
	if otherScrub(bad, "tank", "42") {
		t.Fatal("wrong unit")
	}
	// 模拟旧模板生成的完整任务，双单元和脚本摘要内部一致，但不同于当前模板。
	old := other
	old.Script = strings.Replace(old.Script, "import hashlib", "# previous template\nimport hashlib", 1)
	if otherScrub(old, "tank", "42") {
		t.Fatal("different template")
	}
	previous := old.render("0:0")
	previous[old.path()] = old.Script
	input, err := json.Marshal([]any{files, own.Name, other.Name, own.Script, other.path(), previous})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "python3", "-I", "-c", `
import io,json,os,sys
from unittest.mock import patch
files,timer,other,script,path,previous=json.load(sys.stdin)
ctx={"__name__":"test"}
exec(script.split("\n",1)[1].removesuffix("PY\n"),ctx)
units=[timer,other]
def read(*args):
    if args[0]=='/usr/sbin/zpool':
        return json.dumps({"pools":{"tank":{"pool_guid":"42","state":"ONLINE","scan_stats":{"function":"SCRUB","state":"FINISHED","err_scrub_state":error_state}}}}).encode()
    assert args[0]=='/usr/bin/systemctl'
    if args[1]=='show':
        unit=args[-1]
        target=unit.removesuffix('.timer')+'.service'
        return f"Id={unit}\nLoadState=loaded\nFragmentPath=/etc/systemd/system/{unit}\nNeedDaemonReload=no\nDropInPaths=\nUnit={target}\n".encode()
    return '\n'.join(units).encode()
ctx['read']=read
ctx['trusted']=lambda name:files[name].encode()
def run(allowed):
    with patch.dict(os.environ,{'CREDENTIALS_DIRECTORY':'/synthetic'}), patch('builtins.open',return_value=io.BytesIO(script.encode())),patch('os.path.lexists',return_value=False),patch('os.execl') as launch:
        try:
            ctx['main']('tank','42',timer)
        except (ValueError,KeyError):
            assert not allowed
        assert launch.called==allowed
        if allowed:
            launch.assert_called_once_with('/usr/sbin/zpool','zpool','scrub','tank')
for error_state in ('NONE','FINISHED','CANCELED','ERRORSCRUBBING','UNKNOWN','',None):
    run(error_state in ('NONE','FINISHED','CANCELED'))
error_state='NONE'
with patch.dict(files,previous):
    run(False)
units.append('xfs_scrub_all.timer')
run(False)
def vendor(*args):
    if not args[-1].startswith('xfs_scrub_all.'):
        return read(*args)
    body=read(*args).replace(b'/etc/systemd/system/',b'/usr/lib/systemd/system/')
    if args[-1].endswith('.timer'):
        return body
    return body.replace(b'DropInPaths=',b'DropInPaths='+override)
with patch.dict(ctx,{'read':vendor}), patch.dict(files,{
    '/usr/lib/systemd/system/xfs_scrub_all.timer':'timer',
    '/usr/lib/systemd/system/xfs_scrub_all.service':'service',
}):
    override=b''
    assert ctx['loaded']('xfs_scrub_all.service','/usr/lib/systemd/system/')[1]==b'service'
    run(False)
    override=b'/etc/systemd/system/xfs_scrub_all.service.d/local.conf'
    try:
        ctx['loaded']('xfs_scrub_all.service','/usr/lib/systemd/system/')
        raise AssertionError('drop-in accepted')
    except ValueError:
        pass
    run(False)
with patch.dict(ctx,{'check_xfs':lambda:None}):
    run(True)
units.pop()
for name in ('xfs_scrub_custom.timer','qishu-scrub_foreign.timer','qishu-scrub_0123456789abcdefabcd.timer','zfs-scrub-monthly@tank.timer'):
    units.append(name)
    run(False)
    units.pop()
units.remove(timer)
run(False)
units.append(timer)
files[path]+='exit 0'
run(False)
`)
	cmd.Stdin = bytes.NewReader(input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}
