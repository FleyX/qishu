import base64
import datetime
import hashlib
import json
import os
import re
import secrets
import stat
import subprocess
import sys
import tempfile

ZFS = '/usr/sbin/zfs'
RECORDS = '/var/lib/qishu-snapshots'


def window(job, now):
    start, end = job['start'], job['end']
    return start <= now < end if start <= end else now >= start or now < end


def command(job, *args):
    # 逐次核对本地时间，包括创建后的读取。跨过截止时间不再主动访问池。
    if not window(job, datetime.datetime.now().strftime('%H:%M')):
        raise TimeoutError()
    with tempfile.TemporaryFile(dir='/run') as output, tempfile.TemporaryFile(dir='/run') as errors:
        result = subprocess.run(args, timeout=30, stdout=output, stderr=errors,
                                env={'LC_ALL': 'C', 'PATH': '/usr/sbin:/usr/bin'})
        if output.tell() > 8 << 20:
            raise ValueError()
        output.seek(0)
        return result.returncode, errors.tell() != 0, output.read().decode()


def read(job, *args):
    code, warning, text = command(job, *args)
    if code or warning or not text.endswith('\n'):
        raise ValueError()
    return text[:-1]


def number(value):
    if not re.fullmatch('[1-9][0-9]{0,19}', value) or int(value) >= 2**64:
        raise ValueError()
    return value


def inventory(job, short):
    root = job['dataset']
    pool = root.split('/')[0]

    def check():
        row = read(job, '/usr/sbin/zpool', 'list', '-Hp', '-o', 'name,guid,health', pool)
        if row.split('\t') != [pool, job['poolId'], 'ONLINE']:
            raise ValueError()

    check()
    rows = read(job, ZFS, 'list', '-Hpr', '-t', 'filesystem,volume,snapshot',
                '-o', 'name,type,guid,createtxg,org.qishu:operation', root)
    check()
    expected = {item['dataset']: (item['kind'], item['id']) for item in job['items']}
    actual, found = {}, {}
    for row in rows.split('\n'):
        name, kind, guid, txg, marker = row.split('\t')
        ds, sep, snap = name.partition('@')
        if ds != root and not ds.startswith(root + '/'):
            raise ValueError()
        if ds != root and not job['recursive']:
            continue
        if sep:
            if kind != 'snapshot' or ds in found and snap == short:
                raise ValueError()
            if snap == short:
                found[ds] = number(guid), number(txg), marker
        else:
            if name in actual:
                raise ValueError()
            actual[name] = kind, number(guid)
    if actual != expected:
        raise ValueError()
    return found


def evidence(job, found, marker):
    if (len(found) != len(job['items']) or len({v[1] for v in found.values()}) != 1
            or len({v[0] for v in found.values()}) != len(found)):
        raise ValueError()
    keys = []
    for item in job['items']:
        guid, txg, tag = found[item['dataset']]
        if tag != marker:
            raise ValueError()
        identity = ':'.join([job['poolId'], item['id'], guid, txg])
        keys.append(hashlib.sha256(identity.encode()).hexdigest())
    return keys


def publish(job, keys):
    # 每条证据独占发布，不能覆盖同路径的已有记录。
    os.umask(0o022)
    os.makedirs(RECORDS, mode=0o755, exist_ok=True)
    st = os.lstat(RECORDS)
    if not stat.S_ISDIR(st.st_mode) or st.st_uid or st.st_mode & 0o022:
        raise ValueError()
    for key in keys:
        path = RECORDS + '/' + key
        with open(path, 'x') as out:
            out.write(job['timer'] + ' ' + job['id'])
            out.flush()
            os.fsync(out.fileno())
    fd = os.open(RECORDS, os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def run(job):
    short = 'auto-' + job['id'][:16] + datetime.datetime.now(datetime.timezone.utc).strftime('-%Y%m%d-%H%M%S')
    marker = secrets.token_hex(32)
    try:
        if inventory(job, short):
            return 21
        names = [item['dataset'] + '@' + short for item in job['items']]
        # 单次显式提交，避免 -r 将核对后新增的后代带入操作。
        code, warning, _ = command(job, ZFS, 'snapshot', '-o', 'org.qishu:operation=' + marker, *names)
    except TimeoutError:
        return 20
    except subprocess.TimeoutExpired:
        return 23
    except Exception:
        return 21
    try:
        found = inventory(job, short)
        if code and not found:
            return 22
        if code or warning:
            return 23
        publish(job, evidence(job, found, marker))
        return 0
    except Exception:
        return 23


if __name__ == '__main__':
    try:
        status = run(json.loads(base64.b64decode(sys.argv[1] + '===')))
    except Exception:
        status = 23
    print(['snapshot_window', 'snapshot_scope', 'snapshot_failed', 'snapshot_unknown'][status-20]
          if status else 'snapshot_verified')
    sys.exit(status)
