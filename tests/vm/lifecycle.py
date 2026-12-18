"""复制当前构建到合成状态目录，只对本轮子进程模拟崩溃和撤回。"""
import hashlib
import http.cookiejar
import json
import os
from pathlib import Path
import pwd
import secrets
import shutil
import socket
import ssl
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request


def exercise(base):
    os.umask(0o077)
    state, archive = base / "data", base / "archives"
    state.mkdir()
    archive.mkdir()
    config = base / "config.json"
    binary = base / "qishu"
    shutil.copy("/usr/local/bin/qishu", binary)
    recipient, private, wrong = sys.stdin.buffer.read().splitlines()
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        listen = "127.0.0.1:" + str(sock.getsockname()[1])
    config.write_text(json.dumps(dict(listen=listen)))
    env = dict(PATH="/usr/bin:/bin", QISHU_MODE="native", QISHU_CONFIG=str(config),
               QISHU_DATA_DIR=str(state), QISHU_BACKUP_DIR=str(archive), QISHU_BACKUP_KEEP="2")

    def cli(*args, data=b"", ok=True):
        result = subprocess.run([binary, *args], env=env, input=data, capture_output=True, timeout=30)
        if (result.returncode == 0) != ok:
            raise AssertionError((args[0], result.returncode))

    password = secrets.token_urlsafe(24)
    cli("admin-init", "probe", data=password.encode())
    cli("admin-init", "probe", data=password.encode(), ok=False)
    cli("db-check")
    url = "https://" + listen + "/api/"

    def cycle(crash):
        proc = subprocess.Popen([binary, "serve"], env=env, stdin=subprocess.DEVNULL,
                                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            for _ in range(100):
                assert proc.poll() is None
                try:
                    context = ssl.create_default_context(cafile=str(state / "https.pem"))
                    session = urllib.request.build_opener(urllib.request.ProxyHandler({}),
                        urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()),
                        urllib.request.HTTPSHandler(context=context))
                    with session.open(url+"csrf", timeout=2) as response:
                        token = json.load(response)["data"]["csrf"]
                    break
                except OSError:
                    time.sleep(.1)
            else:
                raise TimeoutError()
            req = urllib.request.Request(url+"session",
                json.dumps(dict(username="probe", password=password)).encode(),
                {"Origin": "https://"+listen, "X-CSRF-Token": token, "Content-Type": "application/json"})
            with session.open(req, timeout=5) as response:
                assert json.load(response)["data"]["username"] == "probe"
            if crash:
                proc.kill()
                assert proc.wait(timeout=10) == -9
        finally:
            if proc.poll() is None:
                proc.terminate()
                proc.wait(timeout=30)

    cycle(True)
    cli("db-check")
    cycle(False)
    print("fresh crash restart ok")
    # 预置一次性测试公钥，仅验证离线备份链路，不代替前端公钥确认。
    (state / "backup.pub").write_bytes(recipient)
    for _ in range(3):
        cli("backup-run")
    copies = sorted(archive.glob("*.age"))
    assert len(copies) == 2
    saved = copies[-1]
    original = saved.read_bytes()
    assert hashlib.sha256(original).hexdigest() in saved.name
    cli("admin-reset", "probe", data=secrets.token_urlsafe(24).encode())
    before = (state/"qishu.db").read_bytes()
    cli("restore", saved, data=wrong, ok=False)
    assert (state/"qishu.db").read_bytes() == before
    cli("reset", ok=False)
    assert (state/"qishu.db").read_bytes() == before
    print("wrong key and noninteractive reset rejected")
    saved.write_bytes(original[:-128])
    cli("restore", saved, data=private, ok=False)
    assert (state/"qishu.db").read_bytes() == before
    saved.write_bytes(original)
    cli("restore", saved, data=private)
    cli("db-check")
    cycle(False)
    # 仅破坏已经验证过恢复的临时副本，确保完整性检查能发现损坏。
    db = state / "qishu.db"
    clean = db.read_bytes()
    try:
        db.write_bytes(b"broken" + clean[6:])
        cli("db-check", ok=False)
    finally:
        db.write_bytes(clean)
    cli("db-check")
    print("corrupt database rejected and original verified")
    backup_hash = hashlib.sha256(saved.read_bytes()).digest()
    binary.unlink()
    assert (state/"qishu.db").is_file()
    assert hashlib.sha256(saved.read_bytes()).digest() == backup_hash
    print("retention damaged restore credentials removal ok")


if __name__ == "__main__" and __debug__:
    assert pwd.getpwuid(os.getuid()).pw_name == "qishu"
    assert subprocess.check_output(["systemd-detect-virt"]).strip() == b"kvm"
    with tempfile.TemporaryDirectory(prefix="qv-life-") as directory:
        exercise(Path(directory))
