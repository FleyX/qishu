"""使用各自的私有索引，求解和提交共用同一个 APT 实例。"""
import hashlib
import json
import os
import sys
import stat
import subprocess
import tempfile

import apt
import apt_pkg


def category(version):
    kinds = set()
    for origin in version.origins:
        if not origin.trusted or origin.origin != "Debian":
            kinds.add("unknown")
        elif origin.label == "Debian-Security" and origin.codename == "trixie-security":
            kinds.add("security")
        elif origin.label == "Debian" and origin.codename in ("trixie", "trixie-updates"):
            kinds.add("regular")
        else:
            kinds.add("unknown")
    return kinds.pop() if len(kinds) == 1 else "unknown"


def row(pkg, remove=False):
    version = None if remove else pkg.candidate
    return dict(name=pkg.fullname, current=pkg.installed.version if pkg.installed else "",
                target=version.version if version else "",
                kind=category(version) if version else "unknown",
                download=version.size if version else 0,
                space=(version.installed_size if version else 0) -
                      (pkg.installed.installed_size if pkg.installed else 0),
                held=pkg._pkg.selected_state == apt_pkg.SELSTATE_HOLD,
                downgrade=bool(version and pkg.installed and version < pkg.installed))


def check_status(records):
    # 半配置、待触发和需要重装的包可能没有可升级候选。
    for record in records:
        want, error, state = record["Status"].split()
        if (want not in ("unknown", "install", "hold", "deinstall", "purge")
                or error != "ok" or state not in ("installed", "config-files", "not-installed")):
            raise RuntimeError()


# Web 与 Helper 分别用自身权限核对，链接、父目录缺失或无权遍历均不能证明缺包。
def missing_package(cache, feature):
    name, path = {
        "smart": ("smartmontools", "/usr/sbin/smartctl"),
        "zfs": ("zfsutils-linux", "/usr/sbin/zpool"),
        "smb": ("samba", "/usr/sbin/smbd"),
        "nfs": ("nfs-kernel-server", "/usr/sbin/exportfs"),
        "rclone": ("rclone", "/usr/bin/rclone"),
    }[feature]
    directory = os.path.dirname(path)
    try:
        if os.path.realpath(directory, strict=True) != directory:
            sys.exit(16)
        try:
            entry = os.lstat(path)
        except FileNotFoundError:
            os.stat(directory)
        else:
            sys.exit(12 if stat.S_ISREG(entry.st_mode) else 16)
    except OSError:
        sys.exit(16)
    if name not in cache:
        sys.exit(11)
    pkg = cache[name]
    if pkg.is_installed:
        sys.exit(12)
    if not pkg.candidate:
        sys.exit(11)
    return pkg


# APT 的 trusted=yes 和自定义签名密钥都不能证明是 Debian 官方索引。
def verify_index(index):
    relative = f"{index.component}/binary-{index.architecture}/Packages"
    filename = index.filename
    suffix = "_" + relative.replace("/", "_")
    prefix, found, extension = filename.rpartition(suffix)
    if not found or extension not in ("", ".lz4", ".xz", ".gz", ".zst"):
        sys.exit(11)
    with tempfile.TemporaryDirectory(dir=".") as work:
        output = work + "/release"
        subprocess.run(["/usr/bin/sqv", "--keyring=/usr/share/keyrings/debian-archive-keyring.pgp",
                        "--output=" + output, "--cleartext", prefix + "_InRelease"],
                       check=True, stdout=subprocess.DEVNULL)
        with open(output) as release:
            hashes = apt_pkg.TagSection(release.read() + "\n")["SHA256"]
    with subprocess.Popen(["/usr/lib/apt/apt-helper", "cat-file", filename],
                          stdout=subprocess.PIPE) as proc:
        digest = hashlib.file_digest(proc.stdout, "sha256").hexdigest()
        if proc.wait() or not any(line.split()[::2] == [digest, relative]
                                  for line in hashes.splitlines()):
            sys.exit(11)


def preview(request, execute=False):
    if (os.getuid() == 0) != execute or open("/etc/debian_version").read().split(".")[0] != "13":
        raise RuntimeError()
    if request["action"] == "install" and not all(os.access(path, os.X_OK) for path in
            ("/usr/bin/apt-get", "/usr/bin/dpkg", "/usr/bin/dpkg-query",
             "/usr/bin/sqv", "/usr/lib/apt/apt-helper")):
        sys.exit(18)
    config = apt_pkg.config
    config.clear("APT::Update")
    config.set("APT::Update::Error-Mode", "any")
    config.set("Dir::State::lists", os.getcwd())
    config.set("Dir::Cache::pkgcache", "")
    config.set("Dir::Cache::srcpkgcache", "")
    config.set("Acquire::Retries", "0")
    config.set("APT::Install-Recommends", "false")
    config.set("APT::Install-Suggests", "false")
    status = config.find_file("Dir::State::status")
    before = os.stat(status)
    if not before.st_size:
        raise RuntimeError()
    with open(status, "rb") as source:
        check_status(apt_pkg.TagFile(source))
    cache = apt.Cache()
    cache.update()
    cache.open()
    # 空源、损坏的 dpkg 状态都不能解释成没有更新。
    if "dpkg" not in cache or not cache["dpkg"].is_installed:
        raise RuntimeError()
    if cache.broken_count or not any(f.index_type == "Debian Package Index"
                                     for f in cache._cache.file_list):
        raise RuntimeError()
    installing = request["action"] == "install"
    upgrades = {} if installing else {p.fullname: p for p in cache if p.is_upgradable}
    updates = [row(p) for p in upgrades.values()]
    selected = list(upgrades) if request["action"] == "all" else request["names"]
    if installing:
        if any(name not in cache or not cache[name].is_installed for name in
               ("python3", "python3-apt", "dpkg", "apt", "sqv", "debian-archive-keyring")):
            sys.exit(18)
        for feature in selected:
            dependency = missing_package(cache, feature)
            upgrades[dependency.fullname] = dependency
        selected = sorted(upgrades)
    changes = []
    archives = {}
    services = set()
    if selected:
        # 求解失败时只定位候选间明确声明的冲突，不把 APT 原始诊断传给 Web。
        candidates = {name: upgrades[name].candidate for name in selected} if installing else {}
        resolver = apt.cache.ProblemResolver(cache)
        try:
            with cache.actiongroup():
                for name in selected:
                    pkg = upgrades[name]
                    pkg.mark_install(auto_fix=False, auto_inst=True, from_user=True)
                    resolver.protect(pkg)
            resolver.resolve()
            if cache.broken_count or any(not (upgrades[n].marked_install if installing else upgrades[n].marked_upgrade) for n in selected):
                raise RuntimeError()
        except (SystemError, RuntimeError, apt_pkg.Error):
            if installing:
                if not execute:
                    for name, candidate in candidates.items():
                        for group in candidate.get_dependencies("Conflicts", "Breaks"):
                            for dep in group:
                                for target in dep.target_versions:
                                    other = target.package.fullname
                                    if other != name and candidates.get(other) == target:
                                        print(json.dumps([name, other]))
                                        sys.exit(17)
                sys.exit(17)
            raise
        verified = set()
        for pkg in cache.get_changes():
            if installing and not pkg.is_installed:
                services.update({
                    "smartmontools": ["smartmontools.service"],
                    "samba": ["smbd.service", "nmbd.service", "samba-ad-dc.service"],
                    "nfs-kernel-server": ["nfs-server.service"],
                    "nfs-common": ["nfs-idmapd.service", "rpc-statd.service"],
                    "rpcbind": ["rpcbind.service"],
                    "zfsutils-linux": ["zfs-import-cache.service", "zfs-mount.service", "zfs-share.service"],
                    "zfs-zed": ["zfs-zed.service"],
                }.get(pkg.name, []))
            if not pkg.marked_delete:
                version = pkg.candidate
                checksum = version.record.get("SHA256", "")
                archives[pkg.fullname] = [checksum, sorted(
                    (o.site, o.origin, o.label, o.codename, o.component, o.trusted)
                    for o in version.origins)]
                if installing and (category(version) == "unknown" or len(checksum) != 64):
                    sys.exit(11)
                if installing:
                    for index, _ in version._cand.file_list:
                        if index.filename not in verified:
                            try:
                                verify_index(index)
                            except (OSError, subprocess.SubprocessError, KeyError, ValueError):
                                sys.exit(11)
                            verified.add(index.filename)
                if execute and (len(checksum) != 64 or not version.origins
                                or any(not o.trusted or o.codename not in
                                       ("trixie", "trixie-security", "trixie-updates", "trixie-backports")
                                       for o in version.origins)):
                    sys.exit(11)
            changes.append(row(pkg, pkg.marked_delete))
            # 包含单元文件只能说明可能受影响，不能证明服务正在运行或一定重启。
            if pkg.is_installed:
                for path in pkg.installed_files:
                    if (os.path.dirname(path) in ("/lib/systemd/system", "/usr/lib/systemd/system")
                            and path.endswith(".service")):
                        services.add(os.path.basename(path))
    if installing:
        for feature in request["names"]:
            missing_package(cache, feature)
    after = os.stat(status)
    if before.st_ino != after.st_ino or before.st_ctime_ns != after.st_ctime_ns:
        raise RuntimeError()
    changes.sort(key=lambda item: item["name"])
    plan = json.dumps([request, changes, sorted(services), archives], sort_keys=True)
    digest = hashlib.sha256(plan.encode()).hexdigest()
    if execute:
        names = set(selected)
        if not changes or any(not p["target"] or p["held"] or p["downgrade"]
                              or (p["current"] and (installing or p["name"] not in names))
                              or p["name"].split(":")[0] == "qishu" for p in changes):
            sys.exit(12)
        if digest != expected or targets != ",".join(p["name"] + "=" + p["target"] for p in changes):
            sys.exit(13)
        if any("confnew" in option or "confdef" in option or "confmiss" in option
               for option in config.value_list("DPkg::Options")):
            sys.exit(12)
        config.set("DPkg::Options::", "--force-confold")
        config.set("DPkg::Use-Pty", "false")
        with open(os.devnull, "rb") as null:
            os.dup2(null.fileno(), 0)
        class Progress(apt.progress.base.InstallProgress):
            def start_update(self):
                os.write(3, b"i")
                super().start_update()

        os.write(3, b"d")
        try:
            sys.exit(0 if cache.commit(install_progress=Progress(), allow_unauthenticated=False) else 14)
        except apt.cache.FetchFailedException:
            sys.exit(15)
        except SystemError:
            sys.exit(14)
    return dict(updates=updates, changes=changes, services=sorted(services), digest=digest)


if __name__ == "__main__" and len(sys.argv) == 1:
    try:
        print(json.dumps(preview(json.load(sys.stdin))))
    except PermissionError:
        sys.exit(16)
elif __name__ == "__main__":
    # 仅在安装子进程恢复 Debian 常规权限，避免维护脚本继承 Helper 的私有掩码。
    os.umask(0o022)
    os.setgid(0)
    os.set_inheritable(3, False)
    request, expected, targets = json.load(sys.stdin)
    # 持有前端锁直到同一求解实例完成提交，锁占用时不等待。
    try:
        apt_pkg.pkgsystem_lock()
    except SystemError:
        sys.exit(10)
    preview(request, True)
