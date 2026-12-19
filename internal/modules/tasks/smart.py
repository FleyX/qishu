import concurrent.futures
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import struct
import subprocess
import sys
import time
import uuid

ROOT = Path('/sys/block')
TOOL = '/usr/sbin/smartctl'
STORE = Path('/var/lib/qishu-smart')


def resolve(identity):
    matches = []
    for disk in ROOT.iterdir():
        if not re.fullmatch(r'sd[a-z]+|nvme[0-9]+n[0-9]+', disk.name):
            continue
        nvme = disk.name.startswith('nvme')
        try:
            seq = int((disk / 'diskseq').read_text())
            raw = (disk / ('wwid' if nvme else 'device/wwid')).read_bytes().strip()
            if not raw.removeprefix(b'eui.').removeprefix(b'naa.').strip(b'0.-'):
                continue
            if hashlib.sha256(raw).hexdigest() == identity:
                dev = os.makedev(*map(int, (disk / 'dev').read_text().split(':')))
                matches.append((disk, seq, dev, nvme))
        except (OSError, ValueError):
            continue
    if len(matches) != 1:
        return None
    return matches[0]


def check(run, kind, plan, current, row):
    if plan['skip']:
        if kind != 'sat':
            return 'powerUnknown'
        try:
            code, output = run('-n', 'idle,3,5')
        except (OSError, ValueError, subprocess.TimeoutExpired):
            return 'powerUnknown'
        lines = output.splitlines()
        if code == 3 and any(re.fullmatch(rb'Device is in (STANDBY(_Y)?|SLEEP) mode, exit\(3\)', line) for line in lines):
            return 'sleeping'
        if not ((code == 0 and b'Device is in ACTIVE or IDLE mode' in lines)
                or (code == 3 and any(re.fullmatch(rb'Device is in IDLE(_[ABC])? mode, exit\(3\)', line) for line in lines))):
            return 'powerUnknown'

    def skipped(code, output):
        if not plan['skip'] or code not in (3, 5):
            return None
        # 盘可能在首次检查后休眠，退出码也可能是普通错误位的组合。
        try:
            data = json.loads(output)
            mode = data.get('power_mode', {}).get('name')
            messages = data.get('smartctl', {}).get('messages', [])
            if code == 3 and (mode in ('STANDBY', 'STANDBY_Y', 'SLEEP') or any(
                    re.fullmatch(r'Device is in (STANDBY(_Y)?|SLEEP) mode, exit\(3\)', msg.get('string', ''))
                    for msg in messages)):
                return 'sleeping'
        except (ValueError, TypeError, AttributeError):
            pass
        return 'powerUnknown'

    def status():
        opts = ['-n', 'standby,3,5'] if plan['skip'] else []
        code, output = run('-j', *opts, '-c', '-l', 'selftest')
        if code < 0 or code & 7:
            return skipped(code, output) or 'unverified', None
        data = json.loads(output)
        if data.get('smart_support', {}).get('available') is False:
            return 'unsupported', None
        if kind == 'sat':
            ata = data.get('ata_smart_data', {})
            if ata.get('capabilities', {}).get('self_tests_supported') is not True:
                return 'unsupported', None
            value = ata['self_test']['status']['value']
            log = data.get('ata_smart_self_test_log', {}).get('standard', {})
            if type(value) is not int or not 0 <= value <= 255 or 9 <= value >> 4 < 15:
                return 'unverified', None
            running = value >> 4 == 15
            rows = log.get('table', [])
            if rows and rows[0]['status']['value'] >> 4 == 15:
                running = True
        else:
            log = data.get('nvme_self_test_log', {})
            value = log.get('current_self_test_operation', {}).get('value')
            if type(value) is not int:
                return 'unsupported', None
            if value and 'attempt' in row and value != {'short': 1, 'long': 2}[plan['test']]:
                return 'unverified', None
            running = value != 0
        if not running and 'attempt' not in row:
            # 只保存关联所需的类型、结果和通电小时，避免原始报告进入记录。
            rows = log.get('table')
            if rows is None and log.get('count') == 0:
                rows = []
            if isinstance(rows, list) and len(rows) <= 21:
                a, b, h = ('type', 'status', 'lifetime_hours') if kind == 'sat' else ('self_test_code', 'self_test_result', 'power_on_hours')
                entries = [[r.get(a, {}).get('value'), r.get(b, {}).get('value'), r.get(h)] for r in rows]
                if all(type(v) is int and 0 <= v <= 2**53 for entry in entries for v in entry):
                    row['prior'] = entries
        return ('running' if running else 'idle'), hashlib.sha256(json.dumps(log, sort_keys=True).encode()).hexdigest()

    state, row['baseline'] = status()
    if state != 'idle':
        return state
    if not current():
        return 'changed'
    row['attempt'] = time.time_ns() // 1000000
    opts = ['-n', 'standby,3,5'] if plan['skip'] else []
    code, output = run('-j', *opts, '-t', plan['test'])
    if code < 0 or not current():
        return 'unknown'
    if reason := skipped(code, output):
        del row['attempt']
        return reason
    if code & 7:
        return 'startFailed'
    return 'started' if status()[0] == 'running' else 'unknown'


def lock_device(fd):
    try:
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        return True
    except BlockingIOError:
        return False


def probe(identity, plan, row):
    target = resolve(identity)
    if not target:
        return 'identity'
    disk, seq, dev, nvme = target
    row.update(device=disk.name, sequence=seq)
    if not nvme and (disk / 'device/vendor').read_text().strip() != 'ATA':
        return 'unsupported'
    if nvme and plan['skip']:
        return 'powerUnknown'
    tool = os.lstat(TOOL)
    if not stat.S_ISREG(tool.st_mode) or tool.st_uid or tool.st_mode & 0o122 != 0o100:
        return 'tool'
    fd = os.open('/dev/' + disk.name, os.O_RDONLY | os.O_NONBLOCK | os.O_NOFOLLOW)
    try:
        info = os.fstat(fd)
        if not stat.S_ISBLK(info.st_mode) or info.st_rdev != dev:
            return 'changed'
        # BLKGETDISKSEQ 与手动路径相同，不能只凭节点名判断换盘。
        if struct.unpack('Q', fcntl.ioctl(fd, 0x80081280, bytes(8)))[0] != seq:
            return 'changed'
        if not lock_device(fd):
            return 'busy'
        kind = 'nvme' if nvme else 'sat'

        def run(*args):
            result = subprocess.run([TOOL, *args, '-d', kind, '/proc/self/fd/' + str(fd)],
                                    pass_fds=(fd,), env={'LC_ALL': 'C'}, timeout=20,
                                    stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
            if len(result.stdout) > 262144:
                raise ValueError()
            return result.returncode, result.stdout

        def current():
            now = os.lstat(TOOL)
            return (now.st_dev, now.st_ino, now.st_ctime_ns) == (tool.st_dev, tool.st_ino, tool.st_ctime_ns) and resolve(identity) == target

        return check(run, kind, plan, current, row)
    finally:
        os.close(fd)


def execute(timer, plan, record, pause=time.sleep):
    invocation = uuid.uuid4().hex

    def one(identity):
        row = dict(size=len(plan['targets']), timer=timer, run=invocation, target=identity, test=plan['test'],
                   at=time.time_ns() // 1000000)
        try:
            state = probe(identity, plan, row)
        except Exception:
            state = 'unknown' if 'attempt' in row else 'unverified'
        row.update(state=state, end=time.time_ns() // 1000000)
        try:
            record(row)
        except OSError:
            print('smart_record_failed', flush=True)
            return 'recordFailed'
        return state

    if plan['parallel']:
        with concurrent.futures.ThreadPoolExecutor(len(plan['targets'])) as pool:
            return list(pool.map(one, plan['targets']))
    states = []
    for identity in plan['targets']:
        if states:
            pause(60)
        states.append(one(identity))
    return states


def record(row):
    line = (json.dumps(row) + '\n').encode()
    fd = os.open(STORE / (row['timer'] + '.jsonl'), os.O_APPEND | os.O_CREAT | os.O_WRONLY | os.O_NOFOLLOW | os.O_NONBLOCK, 0o600)
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_uid or info.st_nlink != 1 or info.st_mode & 0o077:
            raise PermissionError()
        if os.write(fd, line) != len(line):
            raise OSError()
        os.fsync(fd)
    finally:
        os.close(fd)


if __name__ == '__main__':
    os.umask(0o077)
    STORE.mkdir(mode=0o700, exist_ok=True)
    info = STORE.lstat()
    if not stat.S_ISDIR(info.st_mode) or info.st_uid or info.st_mode & 0o077:
        sys.exit(2)
    states = execute(sys.argv[1], json.loads(sys.argv[2]), record)
    sys.exit(int(any(s not in ('started', 'running', 'busy', 'sleeping') for s in states)))
