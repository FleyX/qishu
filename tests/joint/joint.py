import http.cookiejar
import json
import secrets
import ssl
import urllib.request
import subprocess
import time
from pathlib import Path

if not __debug__ or "qishu_joint=1" not in Path("/proc/cmdline").read_text().split():
    raise SystemExit(2)
if subprocess.check_output(["systemd-detect-virt"], text=True).strip() != "qemu":
    raise SystemExit(2)
password = Path("/run/password").read_text().strip()
url = "https://127.0.0.1:7380"

def client():
    opener = urllib.request.build_opener(
        urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()),
        urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile="/var/lib/qishu/https.pem")))

    def api(path, body=None, status=200):
        req = urllib.request.Request(url + "/api/" + path)
        if body is not None:
            req.data = json.dumps(body).encode()
            req.add_header("Origin", url)
            req.add_header("Content-Type", "application/json")
            req.add_header("X-CSRF-Token", api("csrf")["csrf"])
        try:
            response = opener.open(req, timeout=60)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            assert response.status == status, (path, response.status)
            return json.load(response).get("data")
    return api


def login(name="owner"):
    api = client()
    assert api("session", dict(username=name, password=password))["username"] == name
    return api

api = login()
api("accounts", dict(action="create", username="viewer", role="reader", newPassword=password))
viewer = login("viewer")
viewer("identities", dict(action="group", name="blocked"), 403)
viewer("shares", dict(action="smbHistory"), 403)
viewer("audit", status=403)
assert all("directory" not in u and "samba" not in u for u in viewer("identities", dict(action="list"))["users"])

def identity(action, name, smb=None, **fields):
    q = dict(action=action, name=name, **fields)
    r = api("identities", q)
    print(action, name, r["code"])
    assert r["code"] == "preview"
    if smb:
        q["sambaPassword"] = smb
    result = api("identities", dict(q, ticket=r["ticket"], confirmTarget=name, password=password))
    print(action, result["code"])
    assert result["code"] == "ok"
    return r["id"]

for proto, path in [("smb", "/etc/samba/smb.conf"), ("nfs", "/etc/exports.d/qishu.exports")]:
    v = api("shares", dict(action="preview"))
    print(proto, v[proto], v["references"]["complete"])
    assert v[proto]["state"] == "ready"
    assert api("shares", dict(action=proto, ticket=v["ticket"], confirmed=True, confirmTarget=path, password=password))["code"] == "ok"
gid = identity("group", "family")
uid = identity("user", "alice", primary="family", home=True)
identity("deleteUser", "alice", id=uid)
identity("deleteGroup", "family", id=gid)

def run(*args):
    return subprocess.check_output(args, text=True).strip()

def meta(path):
    return run("stat", "-c", "%u:%g:%a", path)

assert meta("/home/alice").startswith(f"{uid}:{gid}:")
assert api("identities", dict(action="group", name="reuse", id=gid))["reuse"]
team = identity("group", "team")
staff = identity("group", "crew", id=1300)
bob = identity("user", "bob", primary="team")
assert team == gid + 1 and bob == uid + 1
assert not Path("/home/bob").exists()
assert run("getent", "passwd", "bob").endswith("/usr/sbin/nologin")
assert api("identities", dict(action="user", name="reuse", primary="team", id=uid))["reuse"]
assert api("identities", dict(action="deleteGroup", name="team", id=team))["code"] == "members"
linux_password = secrets.token_hex(12)
identity("resetPassword", "bob", id=bob, linuxPassword=linux_password)
identity("lockPassword", "bob", id=bob)
assert run("passwd", "-S", "bob").split()[1] == "L"
identity("unlockPassword", "bob", id=bob)
assert run("passwd", "-S", "bob").split()[1] == "P"
identity("enableLogin", "bob", id=bob)
assert run("getent", "passwd", "bob").endswith("/bin/bash")
assert subprocess.run(["runuser", "-u", "nobody", "--", "su", "bob", "-c", "id -u"],
                      input=linux_password + "\n", text=True, check=True, stdout=subprocess.PIPE).stdout.strip() == str(bob)
identity("disableLogin", "bob", id=bob)

def directory(path, action, cancel=False, **fields):
    q = dict(action=action, path=path, **fields)
    r = api("directories", q)
    print(action, path, r["code"], r.get("summary"))
    assert r["code"] == "preview"
    q.update(confirmed=True, ticket=r["ticket"])
    if "scope" in q:
        q.update(password=password, confirm=path)
    r = api("directories", q)
    if q.get("snapshot") and r["code"] != "queued":
        print("snapshot", r["code"], r.get("summary"))
        assert r["code"] == "unknown" and r["summary"]["stop"] == "snapshot"
        return
    if "scope" not in q:
        assert r["code"] == "ok"
        return
    assert r["code"] == "queued"
    for _ in range(100):
        op = next(x for x in api("operations") if x["id"] == r["operation"])
        s = op["summary"]
        if op["status"] != "running":
            print("operation", op["status"], s)
            assert op["status"] == ("cancelled" if cancel else "done")
            return s
        if cancel and s["success"]:
            api("operations/" + r["operation"] + "/cancel", {})
        time.sleep(.1)
    raise TimeoutError()

directory("/srv/team", "create", user="bob", group="team", mode="2770")
assert meta("/srv/team") == f"{bob}:{team}:2770"
units = Path("/etc/systemd/system")
(units / "sample.service").write_text("""[Service]
Type=oneshot
User=bob
ExecStart=/bin/sh /etc/qishu/sample.sh
""")
Path("/etc/qishu/sample.sh").write_text("id -u >>/srv/team/runs\n")
(units / "sample.timer").write_text("""[Timer]
OnActiveSec=1s
OnUnitActiveSec=5s
AccuracySec=100ms
[Install]
WantedBy=timers.target
""")
run("systemctl", "daemon-reload")
run("systemctl", "enable", "--now", "sample.timer")
assert api("identities", dict(action="deleteUser", name="bob", id=bob))["code"] == "taskInUse"
assert api("identities", dict(action="membership", name="bob", id=bob, primary="crew", extra=["team"]))["tasks"] == ["sample.timer"]
identity("membership", "bob", id=bob, primary="crew", extra=["team"])
assert run("id", "-g", "bob") == str(staff)
assert str(team) in run("id", "-G", "bob").split()
print("JOINT_USER_OK")
tree = Path("/srv/tree")
tree.mkdir()
(tree / "acl").mkdir()
(tree / "acl/skip").touch()
(tree / "mounted").mkdir()
run("mount", "-t", "tmpfs", "tmpfs", tree / "mounted")
(tree / "mounted/skip").touch()
(tree / "link").symlink_to(tree / "mounted")
run("setfacl", "-m", "d:u:bob:r-x", tree / "acl")
acl = run("getfacl", "-p", tree / "acl")
for i in range(120):
    (tree / str(i)).touch()
s = directory(str(tree), "adjust", scope="all", mode="0020", remove="0000", fileMode="0020", fileRemove="0000", cancel=True)
assert s["skipped"] == 3 and s["reasons"]["acl"] == s["reasons"]["mount"] == 1
assert 0 < s["success"] < 120 and s["success"] + s["remaining"] == 121
assert sum(bool((tree / str(i)).stat().st_mode & 0o20) for i in range(120)) == s["success"]
assert acl == run("getfacl", "-p", tree / "acl")
for sub in ["acl", "mounted"]:
    assert meta(tree / sub / "skip") == "0:0:644"
print("JOINT_CANCEL_OK")

run("modprobe", "zfs")
run("truncate", "-s", "256M", "/vdev")
run("zpool", "create", "-o", "cachefile=none", "-O", "acltype=posixacl", "-m", "/srv/tank", "tank", "/vdev")
run("zfs", "create", "tank/test")
# 真实的同名快照竞争。第一次请求前由外部管理者占用该名称。
zfs = Path("/usr/sbin/zfs")
zfs.rename("/usr/sbin/zfs.real")
zfs.write_text("""#!/bin/sh
if [ "$1" = snapshot ]; then /usr/sbin/zfs.real "$@" || exit 2; fi
exec /usr/sbin/zfs.real "$@"
""")
zfs.chmod(0o755)
Path("/srv/tank/test/probe").touch()
directory("/srv/tank/test", "replace", scope="all", mode="0700", fileMode="0600", snapshot=True)
assert meta("/srv/tank/test/probe") == "0:0:644"
assert meta("/srv/tank/test") == "0:0:755"
Path("/usr/sbin/zfs.real").replace(zfs)
assert run("zfs", "list", "-H", "-o", "name", "-t", "snapshot").startswith("tank/test@")
s = directory("/srv/tank/test", "replace", scope="all", mode="0700", fileMode="0600", snapshot=True)
assert s["success"] == 2 and meta("/srv/tank/test/probe") == "0:0:600"
assert meta("/srv/tank/test/.zfs/snapshot/" + s["snapshot"].split("@")[1] + "/probe") == "0:0:644"
print("JOINT_ZFS_OK")

smb_password = secrets.token_hex(12)
identity("sambaCreate", "bob", id=bob, smb=smb_password)
reader = identity("user", "reader", primary="team")
guests = identity("group", "guests")
books = dict(name="books", path="/srv/data", writers="bob", readers="reader +guests",
             createMask="0644", directoryMask="0755", browseable=True)
clients = [dict(address="192.0.2.2", writable=True)]

def publish(action, value, expected="ok"):
    view = api("shares", dict(action="preview"))
    if action.startswith("share"):
        q = dict(action=action, share=dict(revision=view["shareRevision"], value=value))
        target = "books"
    else:
        q = dict(action=action, export=dict(version=view["exportRevision"], path="/srv/data", clients=value))
        target = "/srv/data"
    v = api("shares", q)
    print(action, v["code"])
    assert v["code"] == "preview"
    if expected == "conflict":
        external = Path("/etc/exports")
        external.write_text(external.read_text() + "# external\n")
    result = api("shares", dict(q, ticket=v["ticket"], confirmed=True, confirmTarget=target, password=password))
    print(action, result["code"])
    assert result["code"] == expected
    if expected == "conflict":
        assert external.read_text().endswith("# external\n")

publish("shareCreate", books)
publish("exportCreate", clients)
for action, name, number in [("deleteUser", "reader", reader), ("deleteGroup", "guests", guests)]:
    r = api("identities", dict(action=action, name=name, id=number))
    print(name, r["code"])
    assert r["code"] == "shareInUse"
publish("shareUpdate", dict(books, comment="changed"), "conflict")
publish("exportUpdate", [dict(address="192.0.2.2")], "conflict")
print("JOINT_SHARE_OK")

def connection(stage):
    run("systemctl", "is-active", "sample.timer")
    before = Path("/srv/team/runs").read_text()
    assert run("id", "-u", "bob") == str(bob)
    client = ["ip", "netns", "exec", "client"]
    denied = subprocess.run(client + ["smbclient", "//192.0.2.1/books", "-N", "-c", "ls"],
                            capture_output=True, text=True)
    assert denied.returncode and "NT_STATUS_ACCESS_DENIED" in denied.stdout
    Path("/run/sample").write_text(stage)
    subprocess.run(client + ["smbclient", "//192.0.2.1/books", "-A", "/dev/stdin", "-c", f"put /run/sample smb-{stage}"],
                   input=f"username = bob\npassword = {smb_password}\n", text=True, check=True)
    run(*client, "sh", "-ec", """
        mount.nfs -o vers=3,nolock,soft,timeo=10,retrans=1,retry=0 192.0.2.1:/srv/data /mnt
        cmp "/mnt/smb-$1" /run/sample
        cp /run/sample "/mnt/nfs-$1"
        umount /mnt
    """, "client", stage)
    assert meta("/srv/data/smb-" + stage).startswith(f"{bob}:{staff}:")
    assert meta("/srv/data/nfs-" + stage).startswith("65534:65534:")
    assert Path("/srv/data/nfs-" + stage).read_text() == stage
    for _ in range(20):
        extra = Path("/srv/team/runs").read_text().removeprefix(before)
        if extra:
            break
        time.sleep(.5)
    assert extra.splitlines() and set(extra.splitlines()) == {str(bob)}
    print("JOINT_CLIENT_OK", stage)

connection("online")

# 只让本次发布的第一条重载命令遇到真实故障，之后用原工具回退。
for tool, config, fault, action, change in [
    ("/usr/bin/smbcontrol", "/etc/samba/qishu/shares.conf", """
if [ "$2" = reload-config ] && [ ! -e /run/reload ]; then
    mv /run/samba/smbd.pid /run/held
    "$0.real" "$@"
    code=$?
    mv /run/held /run/samba/smbd.pid
    echo "$code" >/run/reload
    exit "$code"
fi
""", "shareUpdate", dict(books, comment="changed")),
    ("/usr/sbin/exportfs", "/etc/exports.d/qishu.exports", """
if [ "$1" = -ra ] && [ ! -e /run/reload ]; then
    unshare -m sh -ec 'mount --bind /var/lib/nfs /var/lib/nfs; mount -o remount,bind,ro /var/lib/nfs; touch /run/nfs-readonly; exec /usr/sbin/exportfs.real -ra'
    code=$?
    echo "$code" >/run/reload
    exit "$code"
fi
""", "exportUpdate", [dict(address="192.0.2.2")]),
]:
    current = Path(config).read_bytes()
    real = Path(tool).rename(tool + ".real")
    Path(tool).write_text("#!/bin/sh\n" + fault + 'exec "$0.real" "$@"\n')
    Path(tool).chmod(0o755)
    publish(action, change, "restored")
    real.replace(tool)
    assert int(Path("/run/reload").read_text()) > 0
    Path("/run/reload").unlink()
    assert current == Path(config).read_bytes()
    assert not Path(config + ".previous").exists()
assert Path("/run/nfs-readonly").exists()
connection("restored")
audit = api("audit")
assert all(value not in json.dumps(audit) for value in (password, linux_password, smb_password))
for action in ["shareUpdate", "exportUpdate"]:
    assert {"pending", "restored"} <= {e["result"] for e in audit if e["action"] == action}
run("systemctl", "disable", "--now", "qishu-web", "qishu-helper")
for service in ["qishu-web", "qishu-helper"]:
    assert run("systemctl", "show", service, "-p", "ActiveState", "--value") == "inactive"
connection("stopped")
for path in ["/usr/local/bin/qishu", units / "qishu-web.service", units / "qishu-helper.service", units / "qishu-web.service.d/panel.conf"]:
    Path(path).unlink()
run("systemctl", "daemon-reload")
connection("removed")
assert Path("/srv/data/smb-online").read_text() == Path("/srv/data/nfs-online").read_text() == "online"
print("QISHU_JOINT_OK")
