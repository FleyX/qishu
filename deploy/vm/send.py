"""单次 SSH 连接，先传产物，来宾确认全新安装后才发送口令。"""
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import secrets
import shlex
import subprocess
import sys

PASSWORD = Path("local/test/admin.password")
PROD_PASSWORD = Path("local/prod/admin.password")
FILES = [Path("bin/qishu"), Path("deploy/systemd/qishu-helper.service"),
         Path("deploy/systemd/qishu-web.service")]


def initialize(stream, password_path=None):
    password_path = password_path or PASSWORD
    with password_path.open("xb") as file:
        os.fchmod(file.fileno(), 0o600)
        password = secrets.token_urlsafe(32).encode() + b"\n"
        file.write(password)
        file.flush()
        os.fsync(file.fileno())
    print(f"admin 初始口令文件 {password_path.absolute()}", flush=True)
    stream.write(password)
    stream.flush()


def confirm(channel, host, binary):
    ready = channel.stdout.readline().split()
    if len(ready) != 3 or ready[0] != b"READY" or ready[2] not in (b"fresh", b"upgrade", b"manage"):
        sys.exit("生产主机预检失败")
    machine = {b"amd64": 62, b"arm64": 183}.get(ready[1])
    if binary[:6] != b"\x7fELF\x02\x01" or machine != int.from_bytes(binary[18:20], "little"):
        sys.exit("生产主机与构建架构不匹配")
    action = "首次安装" if ready[2] == b"fresh" else "升级（会短暂停服）"
    mode = "正常管理模式（允许系统写操作）" if ready[2] != b"upgrade" else "只读观察模式"
    print(f"生产 {host} Debian 13 {ready[1].decode()} {action}，{mode}")
    print(f"SHA-256 {hashlib.sha256(binary).hexdigest()}")
    if input("输入完整生产主机名确认，其他输入取消：") != host:
        sys.exit("已取消生产部署")


def deploy(target, production=False, manage=False):
    if os.getenv("CI") or not target.startswith("root@"):
        sys.exit("禁止 CI 或非指定身份部署")
    host = target[5:]
    if production:
        if not sys.stdin.isatty() or not sys.stdout.isatty():
            sys.exit("生产部署需要交互终端")
        if len(host) > 253 or not re.fullmatch(
                r"([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{1,63}", host):
            sys.exit("生产入口需要固定域名")
    else:
        host = str(ipaddress.IPv4Address(host))
    password_path = PROD_PASSWORD if production else PASSWORD
    for path in (Path("local"), password_path.parent):
        if path == password_path.parent:
            path.mkdir(mode=0o700, exist_ok=True)
        directory = path.lstat()
        if path.is_symlink() or not path.is_dir() or directory.st_uid != os.getuid() or directory.st_mode & 0o077:
            sys.exit("本地私有目录归属或权限异常")
    subprocess.run(["git", "check-ignore", "-q", str(password_path)], check=True)
    if production:
        # 构建和权限测试按常规开发环境运行，部署进程仍用 0077 创建凭据。
        subprocess.run(["make", "check"], check=True, umask=0o022)
        subprocess.run(["go", "test", "-tags", "embedded", "./..."], check=True, umask=0o022)
    files = [path.read_bytes() for path in FILES]
    manifest = [(len(data), hashlib.sha256(data).hexdigest()) for data in files]
    script = Path(__file__).with_name("guest.py").read_text()
    environment = ("manage" if manage else "prod") if production else "test"
    remote = shlex.join(["python3", "-I", "-u", "-c", script, host, environment])
    command = ["ssh", "-T", "-F", "/dev/null", "-oBatchMode=yes",
               "-oStrictHostKeyChecking=yes", "-oUpdateHostKeys=no",
               "-oConnectTimeout=10", target, remote]
    with subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
        try:
            if production:
                confirm(proc, host, files[0])
            proc.stdin.write(json.dumps(manifest).encode() + b"\n")
            for data in files:
                proc.stdin.write(data)
            proc.stdin.flush()
            result = proc.stdout.readline()
            if result == b"FRESH\n":
                initialize(proc.stdin, password_path)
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
        if sys.argv[1:2] == ["--production"] and len(sys.argv) >= 3 and sys.argv[3:] in ([], ["--manage"]):
            deploy(sys.argv[2], production=True, manage=bool(sys.argv[3:]))
        elif len(sys.argv) == 2:
            deploy(sys.argv[1])
        else:
            sys.exit("部署入口参数异常")
    except subprocess.CalledProcessError as error:
        sys.exit(f"本地检查失败，未部署：{error.cmd[0]} 退出码 {error.returncode}")
    except (EOFError, OSError, ValueError, subprocess.SubprocessError) as error:
        sys.exit(f"目标、传输或凭据文件异常，停止部署 ({type(error).__name__})")
