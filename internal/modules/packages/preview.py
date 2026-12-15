"""只在普通账户的空目录刷新，解析与求解均交给系统 APT。"""
import json
import os
import sys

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


def preview(request):
    if os.getuid() == 0 or open("/etc/debian_version").read().split(".")[0] != "13":
        raise RuntimeError()
    config = apt_pkg.config
    config.clear("APT::Update")
    config.set("APT::Update::Error-Mode", "any")
    config.set("Dir::State::lists", os.getcwd())
    config.set("Dir::Cache::pkgcache", "")
    config.set("Dir::Cache::srcpkgcache", "")
    config.set("Acquire::Retries", "0")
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
    upgrades = {p.fullname: p for p in cache if p.is_upgradable}
    updates = [row(p) for p in upgrades.values()]
    selected = list(upgrades) if request["action"] == "all" else request["names"]
    changes = []
    services = set()
    if selected:
        resolver = apt.cache.ProblemResolver(cache)
        with cache.actiongroup():
            for name in selected:
                pkg = upgrades[name]
                pkg.mark_install(auto_fix=False, auto_inst=True, from_user=True)
                resolver.protect(pkg)
        resolver.resolve()
        if cache.broken_count or any(not upgrades[n].marked_upgrade for n in selected):
            raise RuntimeError()
        for pkg in cache.get_changes():
            changes.append(row(pkg, pkg.marked_delete))
            # 包含单元文件只能说明可能受影响，不能证明服务正在运行或一定重启。
            if pkg.is_installed:
                for path in pkg.installed_files:
                    if (os.path.dirname(path) in ("/lib/systemd/system", "/usr/lib/systemd/system")
                            and path.endswith(".service")):
                        services.add(os.path.basename(path))
    after = os.stat(status)
    if before.st_ino != after.st_ino or before.st_ctime_ns != after.st_ctime_ns:
        raise RuntimeError()
    return dict(updates=updates, changes=changes, services=sorted(services))


print(json.dumps(preview(json.load(sys.stdin))))
