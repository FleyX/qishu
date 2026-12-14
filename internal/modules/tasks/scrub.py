import hashlib
import json
import os
import re
import stat
import subprocess
import sys


def read(*args):
    return subprocess.check_output(args, timeout=10, stderr=subprocess.DEVNULL)


def trusted(path):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, 'rb') as source:
        st = os.fstat(fd)
        if (not stat.S_ISREG(st.st_mode) or st.st_uid or st.st_nlink != 1
                or st.st_mode & 0o022 or st.st_size > 65536):
            raise ValueError()
        return source.read(65537)


def loaded(unit, directory='/etc/systemd/system/'):
    keys = 'Id,LoadState,FragmentPath,NeedDaemonReload,DropInPaths,Unit'
    data = read('/usr/bin/systemctl', 'show', '--all', '-p', keys, unit)
    props = dict(line.split('=', 1) for line in data.decode().splitlines())
    path = directory + unit
    if (props['Id'] != unit or props['LoadState'] != 'loaded'
            or props['FragmentPath'] != path or props['NeedDaemonReload'] != 'no'
            or props['DropInPaths']):
        raise ValueError()
    return props, trusted(path)


def check_xfs():
    # 仅排除已核实的 Debian 13 xfsprogs 6.13 双单元，升级或自定义后保守阻断。
    directory = '/usr/lib/systemd/system/'
    props, timer = loaded('xfs_scrub_all.timer', directory)
    _, service = loaded('xfs_scrub_all.service', directory)
    if (props['Unit'] != 'xfs_scrub_all.service'
            or hashlib.sha256(timer).hexdigest() != '8a1e33239d50f70df49cd9ce50a9699fa1f8d833f8b8e8c06c66e3ba4d4756e8'
            or hashlib.sha256(service).hexdigest() != '6e21bdf7f0b03bde94e63aa8264d5164b06f1561fd7f2a9b3f7ff58fcccef343'):
        raise ValueError()


def verify(unit, own, pool, guid, timer):
    # 仅接受同一模板生成的独立任务，双单元或脚本有外部修改时停止。
    service = unit.removesuffix('.timer') + '.service'
    props, config = loaded(unit)
    if props['Unit'] != service or not config.startswith(b'# Managed by Qishu\n# '):
        raise ValueError()
    meta = json.loads(config.splitlines()[1][2:])
    if meta['name'] != unit or meta['user'] != 'root':
        raise ValueError()
    _, body = loaded(service)
    match = re.fullmatch(
        rb'# Managed by Qishu\n\[Service\]\nType=oneshot\nUser=0\nGroup=0\n'
        rb'NoNewPrivileges=yes\nLoadCredential=script:/etc/qishu/tasks/'
        + re.escape(unit.encode()) + rb'-([0-9a-f]{64})\.sh\nExecStart=/bin/sh %d/script\n', body)
    if not match:
        raise ValueError()
    digest = match[1].decode()
    script = trusted('/etc/qishu/tasks/' + unit + '-' + digest + '.sh')
    if hashlib.sha256(script).hexdigest() != digest or script.partition(b'\n')[2] != own.partition(b'\n')[2]:
        raise ValueError()
    header = re.fullmatch(
        r"exec /usr/bin/python3 -I - '([A-Za-z][A-Za-z0-9_.:-]{0,254})' '([1-9][0-9]{0,19})' '([^']+)' <<'PY'",
        script.partition(b'\n')[0].decode())
    if not header:
        raise ValueError()
    target, identity, name = header.groups()
    expected = 'qishu-scrub_' + hashlib.sha256(identity.encode()).hexdigest()[:20] + '.timer'
    if name != unit or expected != unit:
        raise ValueError()
    if unit == timer:
        if target != pool or identity != guid or script != own:
            raise ValueError()
    elif target == pool or identity == guid:
        raise ValueError()


def check_timers(pool, guid, timer):
    if not re.fullmatch(r'qishu-scrub_[0-9a-f]{20}\.timer', timer):
        raise ValueError()
    with open(os.environ['CREDENTIALS_DIRECTORY'] + '/script', 'rb') as f:
        own = f.read(65537)
    units = set()
    for args in [('list-unit-files',), ('list-units', '--all')]:
        data = read('/usr/bin/systemctl', *args, '--plain', '--no-legend', '*.timer')
        units.update(line.split()[0] for line in data.decode().splitlines() if line.strip())
    if timer not in units:
        raise ValueError()
    for unit in units:
        if re.fullmatch(r'qishu-scrub_[0-9a-f]{20}\.timer', unit):
            verify(unit, own, pool, guid, timer)
        elif unit == 'xfs_scrub_all.timer':
            check_xfs()
        elif unit != 'e2scrub_all.timer' and 'scrub' in unit.lower() and not unit.endswith('@.timer'):
            if (not unit.startswith('zfs-scrub') or '@' not in unit
                    or chr(92) in unit or unit.endswith('@' + pool + '.timer')):
                raise ValueError()


def idle(scan):
    states = ('NONE', 'FINISHED', 'CANCELED')
    return (scan.get('function') in ('NONE', 'SCRUB', 'RESILVER')
            and scan.get('state') in states and scan.get('err_scrub_state', 'NONE') in states
            and all(r['state'] in ('COMPLETE', 'CANCELED') for r in scan.get('rebuild_stats', {}).values()))


def main(pool, guid, timer):
    check_timers(pool, guid, timer)
    cron = '/etc/cron.d/zfsutils-linux'
    if os.path.lexists(cron):
        for line in trusted(cron).decode().splitlines():
            if 'scrub' in line and not line.lstrip().startswith('#'):
                if ('/usr/lib/zfs-linux/scrub' not in line or
                        read('/usr/sbin/zfs', 'get', '-H', '-o', 'value', 'org.debian:periodic-scrub', pool).strip() != b'disable'):
                    raise ValueError()
    report = json.loads(read('/usr/sbin/zpool', 'status', '-j', '-p', pool))['pools'][pool]
    if report['pool_guid'] != guid or report['state'] not in ('ONLINE', 'DEGRADED'):
        raise ValueError()
    if 'scan_stats' in report and not idle(report['scan_stats']):
        raise ValueError()
    os.execl('/usr/sbin/zpool', 'zpool', 'scrub', pool)


if __name__ == '__main__':
    try:
        if sys.argv == ['-c', '--check-xfs']:
            check_xfs()
        else:
            main(*sys.argv[1:])
    except Exception:
        # 不将主机配置和命令输出写入任务日志。
        sys.exit(1)
