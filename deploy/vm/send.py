"""单次 SSH 连接，先传产物，来宾确认全新安装后才发送口令。"""
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import secrets
import shlex
import subprocess
import sys

PASSWORD = Path("local/admin.password")
FILES = [Path("bin/qishu"), Path("deploy/systemd/qishu-helper.service"),
         Path("deploy/systemd/qishu-web.service")]


def initialize(stream):
    with PASSWORD.open("xb") as file:
        os.fchmod(file.fileno(), 0o600)
        password = secrets.token_urlsafe(32).encode() + b"\n"
        file.write(password)
        file.flush()
        os.fsync(file.fileno())
    print(f"admin 初始口令文件 {PASSWORD.absolute()}", flush=True)
    stream.write(password)
    stream.flush()


def deploy(target):
    if os.getenv("CI") or not target.startswith("root@"):
        sys.exit("禁止 CI 或非指定身份部署")
    host = str(ipaddress.IPv4Address(target[5:]))
    directory = Path("local").lstat()
    if Path("local").is_symlink() or directory.st_uid != os.getuid() or directory.st_mode & 0o022:
        sys.exit("本地目录归属异常")
    subprocess.run(["git", "check-ignore", "-q", str(PASSWORD)], check=True)
    files = [path.read_bytes() for path in FILES]
    manifest = [(len(data), hashlib.sha256(data).hexdigest()) for data in files]
    script = Path(__file__).with_name("guest.py").read_text()
    remote = shlex.join(["python3", "-I", "-u", "-c", script, host])
    command = ["ssh", "-T", "-F", "/dev/null", "-oBatchMode=yes",
               "-oStrictHostKeyChecking=yes", "-oUpdateHostKeys=no",
               "-oConnectTimeout=10", target, remote]
    with subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
        try:
            proc.stdin.write(json.dumps(manifest).encode() + b"\n")
            for data in files:
                proc.stdin.write(data)
            proc.stdin.flush()
            result = proc.stdout.readline()
            if result == b"FRESH\n":
                initialize(proc.stdin)
                result = proc.stdout.readline()
            proc.stdin.close()
            if proc.wait() or not result.startswith(b"OK "):
                sys.exit("部署未确认，请核对 SSH 身份、服务与备份现场")
            print(result[3:].decode().strip())
        finally:
            if proc.poll() is None:
                proc.terminate()


if __name__ == "__main__":
    os.umask(0o077)
    try:
        deploy(sys.argv[1])
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        sys.exit(f"目标、传输或凭据文件异常，停止部署 ({type(error).__name__})")
