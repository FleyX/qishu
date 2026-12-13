"""仅在 run.sh 创建的一次性项目上执行，失败保留现场。"""
import http.cookiejar
import json
import re
import secrets
import sqlite3
import ssl
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

project, url, cert = sys.argv[1:]
if not __debug__ or not re.fullmatch(r"qishu-test-[0-9a-f]{16}-[0-9a-f]{16}", project):
    sys.exit("需要独立项目并启用断言")
compose = ["docker", "compose", "--env-file", "/dev/null", "-p", project,
           "-f", "tests/docker/compose.yaml"]
password = secrets.token_urlsafe(24)


def dc(*args, data=b"", fail=False):
    result = subprocess.run([*compose, *args], input=data, stdout=subprocess.PIPE, timeout=60)
    assert (result.returncode != 0) == fail, args
    return result.stdout


def client():
    opener = urllib.request.build_opener(
        urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()),
        urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile=cert)))

    def api(path, body=None, status=200):
        req = urllib.request.Request(url + "/api/" + path)
        if body is not None:
            req.data = json.dumps(body).encode()
            req.add_header("Origin", url)
            req.add_header("Content-Type", "application/json")
            req.add_header("X-CSRF-Token", api("csrf")["csrf"])
        try:
            response = opener.open(req, timeout=8)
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


def scan(api, available):
    operation = api("environment", {}, 202)["id"]
    for _ in range(50):
        row = api("operations")[0]
        if row["status"] == "done":
            break
        time.sleep(.1)
    assert row["id"] == operation and row["progress"] == 100 and row["status"] == "done"
    assert api("environment")["helper"] == available
    assert any(e["action"] == "rescan" and e["result"] == "success" for e in api("audit"))


dc("exec", "-T", "web", "qishu", "admin-init", "owner", data=(password+"\n").encode())
dc("stop", "helper")
admin = login()
scan(admin, False)
account = dict(username="viewer", role="reader")
admin("accounts", dict(account, action="create", newPassword=password))
reader = login("viewer")
before = admin("operations")
for path in ["accounts", "audit", "operations", "settings", "events?topic=environment&topic=operations"]:
    reader(path, status=403)
reader("environment", {}, 403)
assert before == admin("operations")
target = next(a for a in admin("accounts") if a["username"] == "viewer")
change = dict(account, action="switch", id=target["id"], confirmed=True)
admin("accounts", change, 400)
assert reader("session")["role"] == "reader"
admin("accounts", dict(change, confirmUsername="viewer", password=password))
reader("session", status=401)
assert login("viewer")("session")["role"] == "admin"
assert any(e["result"] == "denied" for e in admin("audit"))
assert password not in str(admin("audit"))
dc("start", "helper")
time.sleep(6)
scan(admin, True)

admin_operations = admin("operations")
admin_events = admin("audit")

# 只改一次性卷中的合成副本。保留三张业务表，退回已知 v1 结构。
def offline(script, **kwargs):
    return dc("run", "--rm", "-T", "--no-deps", "web", "sh", "-ec",
              "cd /var/lib/qishu; " + script, **kwargs)


dc("stop", "relay", "web")
db = sqlite3.connect(":memory:")
db.deserialize(offline("cat qishu.db"))
db.executescript("""
DROP TABLE history_policy;
DROP TABLE sampling_policy;
DROP TABLE favorites;
DROP TABLE access_modes;
DROP TABLE app_links;
DROP TABLE sessions;
DROP INDEX audit_created_at;
DROP INDEX operations_status;
DELETE FROM schema_versions WHERE version > 1;
""")
old = db.serialize()
offline("umask 077; mv qishu.db original; cat >qishu.db; cp qishu.db qishu.db.v1.test.pending", data=old)
offline("qishu serve", fail=True)
assert offline("cat qishu.db") == old
offline("mv qishu.db.v1.test.pending evidence; qishu db-check")
offline("fault serve", fail=True)
assert offline("cat qishu.db.v1.*.rolled-back") == old == offline("cat qishu.db")
offline("cd /etc/qishu; mv config.json original; umask 077; echo '{' >config.json")
offline("qishu serve", fail=True)
offline("cd /etc/qishu; grep -Fx '{' config.json; mv config.json broken; mv original config.json")
dc("start", "web", "relay")
address = dc("port", "web", "17380").decode().strip()
assert re.fullmatch(r"127[.]0[.]0[.]1:[0-9]+", address)
url = "https://" + address
for _ in range(20):
    try:
        client()("health")
        break
    except (OSError, urllib.error.URLError):
        time.sleep(.5)
assert offline("cat qishu.db.v1.*.bak") == old
assert login()("operations") == admin_operations
assert login("viewer")("session")["role"] == "admin"
events = login()("audit")
assert all(row in events for row in admin_events)
print("旧库升级、未决备份与损坏配置恢复通过")

admin = login()
# 回环经 relay 放行，同一桥上的独立客户端伪造回环来源仍须拒绝。
settings = admin("settings")
listen = "0.0.0.0:7380"
access = dict(listen=listen, trustedNetworks=["127.0.0.1/32"], trustedProxies=[])
pending = admin("settings", dict(access=access, policy=settings["policy"],
                revision=settings["revision"], confirmed=True, confirmListen=listen, password=password))
assert pending["status"] == "pending"
assert admin("settings")["pending"]["id"] == pending["pending"]["id"]
code = subprocess.check_output([
    "docker", "run", "--rm", "-i", "--network", project+"_default", "--read-only",
    "--cap-drop=ALL", "--security-opt=no-new-privileges", "curlimages/curl:latest",
    "-sS", "--max-time", "8", "--cacert", "/dev/stdin", "--connect-to", "127.0.0.1:7380:web:7380",
    "-H", "X-Forwarded-For: 127.0.0.1", "-H", "X-Forwarded-Proto: https",
    "-o", "/dev/null", "-w", "%{http_code}", "https://127.0.0.1:7380/api/health"
], input=Path(cert).read_bytes())
assert code == b"403", code
print("等待真实访问确认超时", flush=True)
time.sleep(123)
admin = login()
assert admin("settings")["access"] == settings["access"]
assert any(e["action"] == "rollbackAccess" and e["result"] == "success" for e in admin("audit"))
