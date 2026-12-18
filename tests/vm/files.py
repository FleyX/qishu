"""仅在专用、已授权的合成样本目录内运行。"""
import json
import secrets
import urllib.parse
import urllib.request
from api import Client


def exercise(api):
    path = "/mnt/qvsrc/files"
    root, = [r for r in api.call("directories", dict(action="roots", path=""))["roots"]
             if r["path"] == path]
    base = dict(path=path, revision=root["revision"])

    def query(action, **kwargs):
        return api.call("directories", dict(base, action=action, **kwargs))

    def transfer(body, data):
        req = urllib.request.Request(api.origin+"/api/transfer", data, {
            "Content-Type": "application/octet-stream", "Origin": api.origin,
            "X-CSRF-Token": api.call("csrf")["csrf"],
            "X-Qishu-Transfer": urllib.parse.quote(json.dumps(body, separators=(",", ":")), safe="")})
        with api.http.open(req, timeout=45) as response:
            return response.read()

    def entry(name):
        row, = [r for r in query("browse")["entries"] if r["name"] == name]
        return dict(relative=name, identity=row["identity"])

    note = entry("note")
    assert query("openText", relative="link", identity=note["identity"])["code"] != "ok"
    result = query("openText", **note)
    assert result["text"] == "initial\n"
    change = dict(note, version=result["version"], draft="验收通过\n")
    preview = query("saveText", **change)
    assert preview["code"] == "preview", preview["code"]
    saved = query("saveText", **change, ticket=preview["ticket"], confirmed=True)
    assert saved["code"] == "ok", saved["code"]
    assert query("openText", **entry("note"))["text"] == change["draft"]
    assert query("saveText", **change)["code"] in ("conflict", "stale")
    print("editor ok")
    data = secrets.token_bytes(2**20)
    name = "sample-" + secrets.token_hex(5)
    upload = dict(action="upload", relative="", identity=query("browse")["identity"],
                  size=len(data), destination=name, conflict="skip")
    preview = query(**upload)
    assert preview["code"] == "preview", preview["code"]
    response = transfer(dict(base, **upload, confirmed=True, ticket=preview["ticket"]), data)
    assert json.loads(response)["data"]["code"] == "ok"
    assert transfer(dict(base, action="download", **entry(name), size=len(data)), b"") == data
    upload["identity"] = query("browse")["identity"]
    assert query(**upload)["code"] == "skipped"
    print("transfer ok")


if __name__ == "__main__" and __debug__:
    client = Client()
    client.login()
    try:
        exercise(client)
    finally:
        client.logout()
