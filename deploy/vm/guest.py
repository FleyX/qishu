"""由本地入口通过 SSH 执行，仅管理本脚本安装的双服务。"""
import fcntl
import grp
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import platform
import pwd
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import time

BIN = Path("/usr/local/bin/qishu")
SYSTEM = Path("/etc/systemd/system")
HELPER = SYSTEM / "qishu-helper.service"
WEB = SYSTEM / "qishu-web.service"
DROP = SYSTEM / "qishu-web.service.d/panel.conf"
FILES = (BIN, HELPER, WEB, DROP)
PANEL = Path("/etc/qishu/panel")
CONFIG = PANEL / "config.json"
STATE = Path("/var/lib/qishu")
MARK = Path("/root/qishu-install.json")
RUNTIME = Path("/run/qishu")
UNITS = (HELPER.name, WEB.name)


def require(condition, reason):
    if not condition:
        raise RuntimeError(reason)


def run(*args, data=None):
    return subprocess.run(args, input=data or b"", stdout=subprocess.PIPE,
                          check=True).stdout.decode().strip()


def ctl(*args):
    return run("systemctl", *args)


def prop(unit, key):
    return ctl("show", "--value", "-p", key, unit)


def digest(path):
    with path.open("rb") as file:
        return hashlib.file_digest(file, "sha256").hexdigest()


def receive(stage, stream, production=False, manage=False):
    specs = json.loads(stream.readline())
    require(len(specs) == 3, "传输清单不完整")
    for path, (size, expected) in zip(FILES, specs):
        target = stage / path.name
        target.write_bytes(stream.read(size))
        require(target.stat().st_size == size and digest(target) == expected,
                f"传输摘要异常 {path.name}")
    if production and not manage:
        # 开关丢失时即使由 systemd 单独重启，也不能以管理模式运行。
        for unit in UNITS:
            with (stage / unit).open("a") as file:
                file.write("\n[Unit]\nConditionPathExists=/etc/qishu/observe\n")
    settings = f"[Service]\nEnvironment=QISHU_CONFIG={CONFIG}\n"
    if production:
        name = sys.argv[1]
        require(len(name) <= 253 and re.fullmatch(
            r"([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{1,63}", name),
            "生产域名无效")
        settings += f"Environment=QISHU_TLS_DNS_NAME={name}\n"
    (stage / DROP.name).write_text(settings)
    header = (stage / BIN.name).read_bytes()[:20]
    arch = run("dpkg", "--print-architecture")
    machine = {"amd64": 62, "arm64": 183}.get(arch)
    require(header[:6] == b"\x7fELF\x02\x01" and machine == int.from_bytes(header[18:], "little"),
            "产物与来宾架构不匹配")


def trusted(path, uid=0, directory=False, mode=None):
    info = path.lstat()
    valid = stat.S_ISDIR(info.st_mode) if directory else (
        stat.S_ISREG(info.st_mode) and info.st_nlink == 1)
    require(valid and info.st_uid == uid and not info.st_mode & 0o022
            and (mode is None or stat.S_IMODE(info.st_mode) == mode)
            and not any("posix_acl" in key for key in os.listxattr(path)),
            f"路径、权限或归属冲突 {path}")


def identity():
    user = pwd.getpwnam("qishu")
    group = grp.getgrnam("qishu")
    require(0 < user.pw_uid < 1000 and user.pw_shell == "/usr/sbin/nologin"
            and user.pw_gid == group.gr_gid != 0 and not group.gr_mem
            and os.getgrouplist("qishu", user.pw_gid) == [user.pw_gid],
            "专用账户冲突")
    return user.pw_uid, user.pw_gid


def observation_identity():
    info = (PANEL.parent / "observe").lstat()
    return info.st_dev, info.st_ino, info.st_ctime_ns


def verify_observation(manage=False):
    marker = PANEL.parent / "observe"
    if manage:
        require(not os.path.lexists(marker), "管理模式下存在观察开关")
        return
    trusted(marker, mode=0o644)
    require(marker.stat().st_size == 0, "观察开关内容异常")


def snapshot(production=False, manage=False):
    uid, gid = identity()
    for path in FILES:
        trusted(path, mode=0o755 if path == BIN else 0o644)
    trusted(DROP.parent, directory=True)
    for path in (STATE, PANEL):
        trusted(path, uid, True, 0o700)
    cert = STATE / "https.pem"
    if os.path.lexists(cert):
        trusted(cert, uid, mode=0o600)
    for path in (CONFIG, STATE / "qishu.db"):
        trusted(path, uid, mode=0o600)
    require(not os.path.lexists(STATE / "settings.pending"), "存在未决配置")
    result = dict(uid=uid, gid=gid, files={p.name: digest(p) for p in FILES})
    if production:
        verify_observation(manage)
        result["environment"] = "prod"
        if manage:
            result["management"] = True
    return result


def verify_runtime():
    trusted(RUNTIME, directory=True, mode=0o710)
    sock = RUNTIME / "helper.sock"
    info = sock.lstat()
    _, gid = identity()
    require(stat.S_ISSOCK(info.st_mode) and info.st_uid == 0 and info.st_gid == gid
            and stat.S_IMODE(info.st_mode) == 0o660, "Helper 套接字冲突")


def verify_units():
    for path in (HELPER, WEB):
        require(prop(path.name, "FragmentPath") == str(path)
                and prop(path.name, "DropInPaths") == (str(DROP) if path == WEB else "")
                and prop(path.name, "NeedDaemonReload") == "no",
                f"单元来源或覆盖冲突 {path.name}")


def preflight(production=False):
    for parent in (BIN.parent, SYSTEM, PANEL.parent, STATE.parent, RUNTIME.parent, MARK.parent):
        for path in reversed([parent, *parent.parents]):
            if path != PANEL.parent or os.path.lexists(path):
                trusted(path, directory=True)
    if PANEL.parent.exists():
        require(PANEL.parent.stat().st_mode & 1, "配置父目录不可穿越")
    if os.path.lexists(MARK):
        trusted(MARK, mode=0o600)
        old = json.loads(MARK.read_text())
        require(snapshot(production, old.get("management", False)) == old, "已有安装与清单不符")
        verify_units()
        for unit in UNITS:
            require(ctl("is-enabled", unit) == "enabled", "服务已被停用")
        check_services()
        verify_runtime()
        return old

    require(not os.path.lexists(PANEL.parent / "observe"), "已有观察开关，拒绝接管")
    for path in (*FILES[:3], DROP.parent, SYSTEM / "qishu-helper.service.d",
                 PANEL, PANEL.parent / "config.json", STATE, RUNTIME):
        require(not os.path.lexists(path), f"已有资源 {path}")
    for lookup in (pwd.getpwnam, grp.getgrnam):
        try:
            lookup("qishu")
        except KeyError:
            continue
        raise RuntimeError("同名账户或组")
    for unit in UNITS:
        status = subprocess.run(["systemctl", "show", "-p", "LoadState", "--value", unit],
                                capture_output=True)
        require(status.returncode in (0, 4) and status.stdout.strip() == b"not-found",
                f"已有单元 {unit}")
        for root in (SYSTEM, Path("/run/systemd/system"), Path("/usr/lib/systemd/system")):
            for path in (root / (unit + ".d"), root / "multi-user.target.wants" / unit):
                require(not os.path.lexists(path), f"单元冲突 {path}")
    require(not any(p.read_text().strip() == "qishu" for p in Path("/proc").glob("[0-9]*/comm")),
            "已有面板进程")
    require(not run("ss", "-Hlnt", "sport = :7380"), "默认端口被占用")


def panel(*args, data=None):
    run("runuser", "-u", "qishu", "--", "env", "-i", "QISHU_MODE=native",
        f"QISHU_CONFIG={CONFIG}", BIN, *args, data=data)


def create():
    run("useradd", "--system", "--user-group", "--no-create-home",
        "--shell", "/usr/sbin/nologin", "qishu")
    uid, gid = identity()
    # 只给新建的父目录开放路径穿越，配置子目录仍由 Web 独占。
    if not PANEL.parent.exists():
        PANEL.parent.mkdir()
        PANEL.parent.chmod(0o711)
    for path in (PANEL, STATE):
        path.mkdir()
        os.chown(path, uid, gid)
    DROP.parent.mkdir()
    with CONFIG.open("x") as file:
        file.write("{}\n")
        os.fchown(file.fileno(), uid, gid)


def stop():
    ctl("stop", WEB.name, HELPER.name)
    for unit in UNITS:
        require(prop(unit, "ActiveState") == "inactive", "服务未停稳")


def backup_directory(production):
    if not production:
        return Path(tempfile.mkdtemp(prefix="qishu.", dir=MARK.parent))
    parent = MARK.parent / "backup"
    parent.mkdir(mode=0o700, exist_ok=True)
    trusted(parent, directory=True)
    name = time.strftime("qishu.%Y%m%d-%H%M%S")
    # 同秒重试或时钟回拨时保留已有备份。
    for index in range(1000):
        dest = parent / (name if not index else f"{name}.{index}")
        try:
            dest.mkdir(mode=0o700)
            return dest
        except FileExistsError:
            continue
    raise RuntimeError("备份目录重名过多")


def backup(old, production):
    dest = backup_directory(production)
    stop()
    print(f"备份目录 {dest}", file=sys.stderr)
    require(snapshot(production, old.get("management", False)) == old, "停服期间资源发生变化")
    # 程序和状态目录同名，沿用手动部署的备份布局。
    saved = {path: dest / ("binary" if path == BIN else path.name)
             for path in (*FILES, MARK, PANEL, STATE)}
    if production and not old.get("management"):
        saved[PANEL.parent / "observe"] = dest / "observe"
    for path, copy in saved.items():
        run("cp", "-aT", path, copy)
        run("diff", "--no-dereference", "-qr", path, copy)
    panel("db-check")
    return saved


def replace(path, source):
    with tempfile.TemporaryDirectory(dir=path.parent) as tmp:
        candidate = Path(tmp) / path.name
        run("install", "-m", "0755" if path == BIN else "0644", source, candidate)
        require(digest(candidate) == digest(source), "安装摘要异常")
        candidate.replace(path)


def check_services():
    uid, _ = identity()
    for unit, owner in zip(UNITS, (0, uid)):
        ctl("is-active", unit)
        pid = int(prop(unit, "MainPID"))
        proc = Path("/proc") / str(pid)
        require(pid > 0 and proc.stat().st_uid == owner and (proc / "exe").samefile(BIN)
                and prop(unit, "NRestarts") == "0", f"运行身份或重启状态异常 {unit}")
    return pid


def listening():
    for _ in range(30):
        pid = check_services()
        rows = run("ss", "-Hltnp").splitlines()
        endpoints = [row.split()[3] for row in rows if f"pid={pid}," in row]
        if len(endpoints) == 1 and (RUNTIME / "helper.sock").is_socket():
            verify_runtime()
            return endpoints[0]
        time.sleep(0.5)
    raise RuntimeError("无法核实双服务监听")


def link(endpoint, host, config):
    address, port = endpoint.rsplit(":", 1)
    if config.get("trustedProxies"):
        return "可信代理已配置，无法推断外部 HTTPS 地址"
    if address in ("*", "0.0.0.0", host) and port.isdecimal():
        return f"https://{host}:{port}"
    return "监听未覆盖已知 IPv4 地址，无法确定外部链接"


def check_observation_http(endpoint, manage=False):
    # 在 Web 身份下使用本机证书，只请求健康路径。正常模式会为 OPTIONS 返回 405。
    address, port = endpoint.rsplit(":", 1)
    address = address.strip("[]")
    if address in ("*", "0.0.0.0", "::"):
        address = "127.0.0.1" if address == "0.0.0.0" else "::1"
    probe = """
import http.client, ssl, sys
context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
context.load_verify_locations(cafile=sys.argv[3])
client = http.client.HTTPSConnection(sys.argv[1], int(sys.argv[2]), context=context, timeout=5)
for method in ("GET", "OPTIONS"):
    client.request(method, "/api/health")
    response = client.getresponse()
    response.read(4096)
    print(response.status)
client.close()
"""
    result = run("runuser", "-u", "qishu", "--", "python3", "-I", "-c",
                 probe, address, port, STATE / "https.pem")
    require(result.splitlines() == ["200", "405" if manage else "403"],
            "未确认 Web 管理模式" if manage else "未确认 Web 观察模式")


def activate(production=False, manage=False):
    verify_units()
    if production:
        verify_observation(manage)
    ctl("start", *UNITS)
    endpoint = listening()
    if production:
        verify_observation(manage)
        check_observation_http(endpoint, manage)
    return endpoint


def deploy(stage, stream, production=False, expected=None, manage=False, marker_id=None):
    old = preflight(production)
    if production:
        require(expected == old, "预检后安装状态变化")
    previous = bool(old and old.get("management"))
    require(not production or old or manage, "首次安装须为管理模式")
    require(not previous or manage, "禁止隐式切换管理模式")
    password = None
    if old:
        saved = backup(old, production)
    else:
        print("FRESH", flush=True)
        password = stream.readline()
        require(len(password) == 44, "未收到本地初始口令")
        create()

    changed = {}
    try:
        for path in FILES:
            if old:
                require(digest(path) == old["files"][path.name], "安装期间文件发生变化")
            else:
                require(not os.path.lexists(path), "安装目标已存在")
            source = stage / path.name
            expected = digest(source)
            replace(path, source)
            changed[path] = expected
        ctl("daemon-reload")
        verify_units()
        if old and manage and not previous:
            # 停服、备份、单元替换均成功后，最后移除预检时核对的开关。
            marker = PANEL.parent / "observe"
            verify_observation()
            require(observation_identity() == marker_id and digest(marker) == digest(saved[marker]),
                    "观察开关已变化，拒绝移除")
            marker.unlink()
    except Exception:
        # 新服务尚未运行，只撤回本次确定已写入且仍匹配的文件。
        if old:
            for path, expected in changed.items():
                trusted(path)
                require(digest(path) == expected and digest(saved[path]) == old["files"][path.name],
                        "无法安全恢复")
                replace(path, saved[path])
            require(snapshot(production, old.get("management", False)) == old, "旧文件复核失败")
            ctl("daemon-reload")
            activate(production, previous)
            print("已恢复旧版并核实监听", file=sys.stderr)
        raise

    if not old:
        panel("admin-init", "admin", data=password)
        ctl("enable", *UNITS)
    try:
        endpoint = activate(production, manage)
        current = snapshot(production, manage)
        require(current["files"] == {p.name: value for p, value in changed.items()}, "安装后摘要变化")
        config = json.loads(run("runuser", "-u", "qishu", "--", "cat", CONFIG))
        result = link(endpoint, sys.argv[1], config)
        if production:
            result = ("已核验正常管理模式和双服务 " if manage else "已核验只读观察开关和双服务 ") + result
        (stage / MARK.name).write_text(json.dumps(current))
        (stage / MARK.name).replace(MARK)
    except Exception:
        stop()
        raise
    print("OK", result)


def production_mode(old, explicit):
    # 旧观察实例只在明确要求时提权，常规升级沿用登记模式。
    if old is None:
        return True, "fresh"
    if explicit or old.get("management"):
        return True, "manage"
    return False, "upgrade"


def main():
    os.umask(0o077)
    os.environ["PATH"] = "/usr/sbin:/usr/bin:/sbin:/bin"
    release = platform.freedesktop_os_release()
    require(os.getuid() == os.geteuid() == 0 and release["ID"] == "debian"
            and release["VERSION_ID"] == "13", "需要 Debian 13 来宾 root")
    require(len(sys.argv) == 3 and sys.argv[2] in ("prod", "manage", "test"), "部署环境无效")
    production = sys.argv[2] != "test"
    manage = sys.argv[2] == "manage"
    marker_id = None
    if not production:
        ipaddress.IPv4Address(sys.argv[1])
        require(run("systemd-detect-virt", "--vm") != "none", "未识别虚拟机")
    trusted(MARK.parent, directory=True)
    for tool in ("dpkg", "ss", "diff", "cp", "install", "runuser", "systemctl", "useradd"):
        require(shutil.which(tool), f"来宾缺少 {tool}")
    expected = None
    if production:
        expected = preflight(True)
        manage, action = production_mode(expected, manage)
        if manage and expected and not expected.get("management"):
            marker_id = observation_identity()
        arch = run("dpkg", "--print-architecture")
        print("READY", arch, action, flush=True)
        # 收到产物前不在远端创建临时文件。
        require(sys.stdin.buffer.peek(1), "未收到部署产物")
    with tempfile.TemporaryDirectory(dir=MARK.parent) as tmp:
        stage = Path(tmp)
        receive(stage, sys.stdin.buffer, production, manage)
        lock = os.open(MARK.parent, os.O_DIRECTORY | os.O_RDONLY)
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            deploy(stage, sys.stdin.buffer, production, expected, manage, marker_id)
        finally:
            os.close(lock)


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        reason = error if isinstance(error, RuntimeError) else type(error).__name__
        if isinstance(error, subprocess.CalledProcessError):
            reason = f"{error.cmd[0]} 退出码 {error.returncode}"
        sys.exit(f"部署中止，保留现场，请复核服务及备份。{reason}")
