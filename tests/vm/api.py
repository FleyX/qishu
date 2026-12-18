"""只向经独立核对的隔离来宾发起请求，不输出响应正文或凭据。"""
import http.cookiejar
import ipaddress
import json
import os
from pathlib import Path
import ssl
import time
import urllib.error
import urllib.parse
import urllib.request


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


class Client:
    def __init__(self):
        self.origin = os.environ["QISHU_VM"]
        host = ipaddress.IPv4Address(urllib.parse.urlsplit(self.origin).hostname)
        if self.origin != f"https://{host}:7380" or not host.is_private:
            raise ValueError("需要隔离来宾地址")
        self.http = urllib.request.build_opener(
            NoRedirect(), urllib.request.ProxyHandler({}),
            urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()),
            urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile="local/test/vm-cert.pem")))

    def call(self, path, body=None, status=200, method=None, csrf=True):
        req = urllib.request.Request(self.origin + "/api/" + path, method=method)
        if body is not None or method == "DELETE":
            if body is not None:
                req.data = json.dumps(body).encode()
                req.add_header("Content-Type", "application/json")
            req.add_header("Origin", self.origin)
            if csrf:
                req.add_header("X-CSRF-Token", self.call("csrf")["csrf"])
        try:
            response = self.http.open(req, timeout=45)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            if response.status != status:
                raise AssertionError((path, response.status, status))
            if status == 200:
                return json.load(response)["data"]

    def login(self, name="admin", password=None):
        user = self.call("session", dict(username=name, password=password or
                         Path("local/test/admin.password").read_text().strip()))
        if user["username"] != name:
            raise AssertionError("会话身份不符")

    def logout(self):
        self.call("session", method="DELETE")
        self.call("session", status=401)


if __name__ == "__main__":
    api = Client()
    api.call("health")
    api.call("accounts", status=401)
    api.login()
    failed = []
    try:
        now = int(time.time()*1000)
        paths = """session tasks protection zfs/snapshots zfs/datasets zfs/monitor zfs/pools
        disks dashboard/stopped tasks/failures network network/listeners monitor packages
        environment operations accounts audit settings notifications alerts channels deliveries
        dashboard/sensors dashboard navigation""".split()
        paths.append(f"monitor/history?from={now-3600000}&to={now}")
        for path in paths:
            try:
                data = api.call(path)
                print(path.split("?")[0], "ok", len(data) if isinstance(data, list) else "")
            except AssertionError as error:
                print(error)
                failed.append(path)
        api.call("identities", {"action":"list"}, status=403, csrf=False)
        for path in ("identities", "services", "remotes", "power"):
            api.call(path, {"action": "status" if path == "power" else "list"})
            print(path, "ok")
    finally:
        api.logout()
    if failed:
        raise SystemExit(1)
