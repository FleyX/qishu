"""以隔离来宾的 qishu 用户发送只读和无确认的服务帧，验证观察模式独立拒绝。"""
import datetime
import json
import os
from pathlib import Path
import pwd
import socket
import subprocess


def request(action):
    query = dict(action=action)
    if action == "stop":
        query["name"] = "qvprobe.service"
    deadline = datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(seconds=5)
    frame = dict(service=dict(owner="a"*64, admin=True, query=query),
                 deadline=deadline.isoformat())
    with socket.socket(socket.AF_UNIX) as conn:
        conn.settimeout(7)
        conn.connect("/run/qishu/helper.sock")
        conn.sendall(json.dumps(frame).encode())
        conn.shutdown(socket.SHUT_WR)
        with conn.makefile("rb") as stream:
            return stream.read()


if __name__ == "__main__" and __debug__:
    assert pwd.getpwuid(os.getuid()).pw_name == "qishu"
    assert subprocess.check_output(["systemd-detect-virt"]).strip() == b"kvm"
    assert Path("/etc/qishu/observe").is_file()
    assert json.loads(request("list"))["code"] == "ok"
    assert request("stop") == b""
    print("helper observation ok")
