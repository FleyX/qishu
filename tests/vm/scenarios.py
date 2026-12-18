"""需要专用测试来宾、已确认的恢复点及人工准备的样本池。"""
import secrets
import sys
from api import Client


def reader(admin):
    name = "qa" + secrets.token_hex(5)
    password = secrets.token_urlsafe(24)
    admin.call("accounts", dict(action="create", username=name, role="reader", newPassword=password))
    row, = [r for r in admin.call("accounts") if r["username"] == name]
    target = dict(username=name, id=row["id"], role="reader", confirmed=True)
    user = Client()
    try:
        user.login(name, password)
        for path in ("audit", "accounts", "settings", "network/listeners", "operations"):
            user.call(path, status=403)
        for path in ("network", "monitor", "disks", "tasks"):
            user.call(path)
        user.call("directories", dict(action="roots", path=""), status=403)
        admin.call("accounts", dict(target, action="disable"))
        user.call("session", status=401)
        admin.call("accounts", dict(target, action="enable"))
        user.login(name, password)
        user.logout()
    finally:
        admin.call("accounts", dict(target, action="delete"))
        assert not any(r["id"] == target["id"] for r in admin.call("accounts"))


def snapshot(admin):
    path = "zfs/snapshots/create"
    body = dict(dataset="qvsrc/files", name="qa1", recursive=True)
    result = admin.call(path, body)
    if result["code"] == "wake":
        result = admin.call(path, dict(body, wake=result["wake"]))
    assert result["code"] == "preview" and len(result["items"]) == 2, result["code"]
    result = admin.call(path, dict(confirmed=True, receipt=result["receipt"]))
    assert result["code"] == "ok", result["code"]


if __name__ == "__main__":
    if not __debug__ or len(sys.argv) != 2:
        raise SystemExit(2)
    scenario = {"reader": reader, "snapshot": snapshot}[sys.argv[1]]
    client = Client()
    client.login()
    try:
        scenario(client)
    finally:
        client.logout()
