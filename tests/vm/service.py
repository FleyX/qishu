"""在隔离来宾创建专用 systemd 测试单元，经面板控制并逐步对照原生状态。"""
import secrets
import subprocess
from api import Client


def exercise(client):
    name = "qvprobe-" + secrets.token_hex(6) + ".service"
    path = "/etc/systemd/system/" + name
    unit = """[Unit]
Description=Qishu VM probe
[Service]
User=nobody
ExecStart=/usr/bin/sleep 3600
[Install]
WantedBy=multi-user.target
"""
    host = client.origin.split("/")[2].split(":")[0]

    def guest(command, data=None):
        return subprocess.check_output([
            "ssh", "-F", "/dev/null", "-oBatchMode=yes", "-oStrictHostKeyChecking=yes",
            "-oConnectTimeout=8", "root@" + host, command], input=data, text=True,
            timeout=45).strip()

    if guest("systemd-detect-virt") != "kvm":
        raise RuntimeError("仅限指定的 KVM 测试来宾")
    print("unit", name)
    # 名称完全由本地随机值构造。独占创建并记录 inode，异常时不清理替换过的文件。
    inode = guest(f"set -Ce; umask 022; cat >{path}; stat -c %i {path}", unit)
    try:
        guest("systemctl daemon-reload")
        for action, active, boot in [
            ("enable", "inactive", "enabled"), ("disable", "inactive", "disabled"),
            ("start", "active", "disabled"), ("restart", "active", "disabled"),
            ("stop", "inactive", "disabled"),
        ]:
            query = dict(name=name, action=action)
            preview = client.call("services", query)
            result = client.call("services", dict(query, confirmed=True, ticket=preview["ticket"]))
            assert result["code"] == "ok"
            assert guest(f"systemctl show {name} -p ActiveState --value") == active
            assert guest(f"systemctl show {name} -p UnitFileState --value") == boot
            print(action, active, boot)
    finally:
        if guest(f"stat -c %i {path}") != inode or guest(f"cat {path}") != unit.strip():
            raise RuntimeError("测试服务身份变化，保留现场")
        guest(f"set -e; systemctl stop {name}; systemctl disable {name}; "
              f"rm -- {path}; systemctl daemon-reload")
        assert guest(f"systemctl show {name} -p LoadState --value") == "not-found"


if __name__ == "__main__" and __debug__:
    api = Client()
    api.login()
    try:
        exercise(api)
    finally:
        api.logout()
