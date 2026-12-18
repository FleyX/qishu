"""仅在已启动观察模式的来宾验证，所有拒绝样本均不携带有效确认。"""
from api import Client


def check(client):
    for path in ("session", "session?observe=true"):
        assert client.call(path).get("observation") is True
    for path in ("services", "identities", "shares", "processes"):
        result = client.call(path, {"action": "list"})
        assert result["code"] == "ok", path
    for path, action in [
        ("services", "stop"), ("processes", "terminate"), ("identities", "group"),
        ("shares", "preview"), ("power", "reboot"), ("directories", "grant"),
        ("tasks/editor", "save"), ("packages", "install"), ("zfs/create", "create"),
        ("disks/initialize", "initialize"), ("settings", "save"), ("accounts", "create"),
        ("transfer", "upload"), ("backups", "create"), ("password", "change"),
        ("operations/sample/cancel", "cancel"), ("disks/check", "check"),
        ("monitor", "save"), ("remotes", "save"), ("channels", "test"),
    ]:
        client.call(path, {"action": action}, status=403)
        print(path, "denied")


if __name__ == "__main__" and __debug__:
    api = Client()
    api.login()
    try:
        check(api)
    finally:
        api.logout()
