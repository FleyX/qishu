import base64
import contextlib
import fcntl
import hashlib
import json
import os
import re
import secrets
import stat
import subprocess
import sys
import tempfile
import time

ROOT = '/var/lib/qishu-drills'
ZFS = '/usr/sbin/zfs'


class OutsideWindow(Exception):
    pass


def require(value):
    if not value:
        raise ValueError()


def check_window():
    if config['window']:
        start, end = config['window'].split('-')
        now = time.strftime('%H:%M')
        if not (start <= now < end if start < end else now >= start or now < end):
            raise OutsideWindow()


def command(*args, data=None):
    check_window()
    return subprocess.check_output(args, input=data, timeout=30, text=True,
                                   stderr=subprocess.DEVNULL).rstrip('\n')


def identity(name, kind, fields='', expected=None):
    row = command(ZFS, 'list', '-Hp', '-t', kind, '-o',
                  'name,guid,createtxg' + fields, name).split('\t')
    require(len(row) >= 3 and row[0] == name and row[3:] == (expected or []))
    require(all(i.isdecimal() and 0 < int(i) < 2**64 for i in row[1:3]))
    return row[:3]


def scan():
    return [identity(pool, 'filesystem'),
            identity(dataset, 'filesystem', ',encryption,receive_resume_token', ['off', '-']),
            identity(point, 'snapshot', ',defer_destroy', ['off'])]


def digest(value):
    return hashlib.sha256(json.dumps(value).encode()).hexdigest()


def trusted_directory(fd):
    info = os.fstat(fd)
    require(info.st_uid == 0 and stat.S_IMODE(info.st_mode) == 0o700)


def unique_object(pairs):
    obj = dict(pairs)
    require(len(obj) == len(pairs))
    return obj


def hexadecimal(value, size):
    return isinstance(value, str) and len(value) == size and re.fullmatch('[0-9a-f]+', value)


def clone_name(name):
    prefix = pool + '/qishu_drill_'
    return isinstance(name, str) and name.startswith(prefix) and hexadecimal(name[len(prefix):], 24)


def check_row(row, name):
    require(type(row) is list and len(row) == 3 and row[0] == name)
    for value in row[1:]:
        require(isinstance(value, str) and re.fullmatch('[1-9][0-9]{0,19}', value) and int(value) < 2**64)


def check_record(r):
    keys = set('version previous point anchor identity invocation guid at status readable samples integrity leftover'.split())
    require(type(r) is dict and type(r['version']) is int and r['version'] == 1 and r['point'] == point)
    require(hexadecimal(r['invocation'], 32) and hexadecimal(r['anchor'], 64))
    now = time.time_ns() // 1000000
    require(type(r['at']) is int and 0 < r['at'] <= now)
    status = r['status']
    require(status in ('unknown', 'failed', 'outside_window', 'verified'))
    if status != 'unknown':
        keys.add('end')
        require(type(r['end']) is int and r['at'] <= r['end'] <= now)
    previous, leftover = r['previous'], r['leftover']
    require(type(previous) is list and len(previous) <= 16 and all(map(clone_name, previous)))
    require(len(set(previous)) == len(previous) and leftover not in previous)
    require(leftover == '' or clone_name(leftover))
    rows = r['identity']
    if rows != []:
        require(type(rows) is list and len(rows) == 3)
        for row, name in zip(rows, (pool, dataset, point)):
            check_row(row, name)
        require(rows[2][1] == r['guid'] and digest(rows) == r['anchor'])
        require(rows[0] == rows[1] if pool == dataset else rows[0][1] != rows[1][1])
        require(rows[2][1] not in (rows[0][1], rows[1][1]))
    else:
        require(r['guid'] == '')
    if 'reference' in r:
        keys.add('reference')
        require(rows and hexadecimal(r['reference'], 64))
    if leftover:
        require('reference' in r)
    if 'clone' in r:
        keys.update(('clone', 'marker'))
        clone = r['clone']
        require('reference' in r and hexadecimal(r['marker'], 48) and clone_name(clone[0]))
        check_row(clone, clone[0])
        require(clone[1] not in [row[1] for row in rows] and int(clone[2]) > int(rows[2][2]))
        require(clone[0] not in previous and (not leftover or leftover == clone[0]))
    count = r['samples']
    require(type(count) is int and 0 <= count <= 8 and type(r['readable']) is bool)
    if r['readable']:
        keys.add('actual')
        require('clone' in r and hexadecimal(r['actual'], 64))
        require((count == 0) == (r['reference'] == digest([])))
        matched = r['actual'] == r['reference']
        require(r['integrity'] == (('verified' if count else 'none') if matched else 'mismatch'))
        require(status != 'unknown' and (matched or status != 'verified'))
        require(not matched or status == 'verified' or leftover)
    else:
        require(count == 0 and r['integrity'] == 'unknown')
    if status == 'verified':
        require(r['readable'] and not leftover)
    if status == 'unknown':
        require(bool(leftover) == bool(rows))
    require(set(r) == keys)


def last_record():
    directory = os.open(ROOT, os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        trusted_directory(directory)
        fd = os.open(os.path.basename(path), os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=directory)
        with os.fdopen(fd) as f:
            info = os.fstat(fd)
            require(stat.S_ISREG(info.st_mode) and info.st_uid == 0 and
                    stat.S_IMODE(info.st_mode) == 0o600 and info.st_size <= 32768)
            record = json.load(f, object_pairs_hook=unique_object)
        check_record(record)
        return record
    finally:
        os.close(directory)


def preview(review):
    result = {}
    if review:
        try:
            evidence = last_record()
            result['drill'] = evidence
            evidence['current'] = False
        except FileNotFoundError:
            pass
    try:
        rows = scan()
    except Exception:
        if not review:
            raise
    else:
        anchor = digest(rows)
        if 'drill' in result:
            evidence['current'] = evidence['anchor'] == anchor and evidence['identity'] == rows
        result.update(anchor=anchor, revision=anchor, items=[dict(
            source=dataset, target=point, point=point.split('@')[1],
            guid=rows[-1][1], mode='drill', baseline='')])
    print(json.dumps(result))


def save(record):
    # 先落盘候选名，进程异常退出后只核对，不自动重试销毁。
    with tempfile.NamedTemporaryFile(dir=ROOT, delete=False, mode='w') as f:
        json.dump(record, f)
        f.flush()
        os.fsync(f.fileno())
    os.replace(f.name, path)
    os.fsync(lock)


@contextlib.contextmanager
def mounted(name):
    # 不使用共享挂载树或数据集继承的挂载路径。
    folder = tempfile.mkdtemp(dir='/run', prefix='qishu-drill-')
    try:
        command('/usr/bin/mount', '-n', '-i', '-t', 'zfs', '-o',
                'ro,noexec,nosuid,nodev,zfsutil', name, folder)
        try:
            flags = os.ST_RDONLY | os.ST_NODEV | os.ST_NOSUID | os.ST_NOEXEC
            require(os.statvfs(folder).f_flag & flags == flags)
            with open('/proc/self/mountinfo') as f:
                require(any(line.split()[4] == folder and
                            line.split(' - ')[1].split()[:2] == ['zfs', name] for line in f))
            yield folder
        finally:
            subprocess.run(['/usr/bin/umount', '-n', '-i', folder], check=True,
                           timeout=30, stderr=subprocess.DEVNULL)
    finally:
        os.rmdir(folder)


def samples(folder):
    result = {}
    remaining = 4096

    def visit(directory, depth):
        nonlocal remaining
        check_window()
        with os.scandir(directory) as entries:
            while remaining and len(result) < 8:
                check_window()
                entry = next(entries, None)
                if entry is None:
                    return
                remaining -= 1
                if entry.name != '.zfs':
                    check_window()
                    info = entry.stat(follow_symlinks=False)
                    if stat.S_ISDIR(info.st_mode) and depth < 8:
                        visit(entry.path, depth + 1)
                    elif stat.S_ISREG(info.st_mode) and 0 < info.st_size <= 16 << 20:
                        check_window()
                        with open(entry.path, 'rb') as f:
                            result[os.path.relpath(entry.path, folder)] = hashlib.file_digest(f, 'sha256').hexdigest()

    visit(folder, 0)
    return result


# 同一事务核对池、数据集、来源和克隆。原快照延迟销毁时释放最后一个克隆会连带删除来源。
DESTROY = """
local a=(...).argv
for i=1,10,3 do
  assert(tostring(zfs.get_prop(a[i],"guid"))==a[i+1])
  assert(tostring(zfs.get_prop(a[i],"createtxg"))==a[i+2])
end
local n=a[10]
assert(zfs.get_prop(a[7],"defer_destroy")=="off")
assert(zfs.get_prop(n,"origin")==a[7])
assert(zfs.get_prop(n,"readonly")=="on")
local marker,source=zfs.get_prop(n,"qishu:drill")
assert(marker==a[13] and source==n)
assert(zfs.get_prop(n,"written")==0)
assert(zfs.get_prop(n,"canmount")=="noauto")
assert(zfs.get_prop(n,"exec")=="off" and zfs.get_prop(n,"devices")=="off" and zfs.get_prop(n,"setuid")=="off")
assert(zfs.get_prop(n,"sharenfs")=="off" and zfs.get_prop(n,"sharesmb")=="off")
for c in zfs.list.children(n) do error("child") end
for s in zfs.list.snapshots(n) do error("snapshot") end
for b in zfs.list.bookmarks(n) do error("bookmark") end
assert(zfs.sync.destroy(n)==0)
"""


def cleanup(rows, token):
    args = []
    for name, guid, txg in rows:
        args.extend([name, str(int(guid) if int(guid) < 2**63 else int(guid) - 2**64), txg])
    command(ZFS, 'program', '--', pool, '-', *args, token, data=DESTROY)


def exercise(record):
    rows = scan()
    require(digest(rows) == config['anchor'])
    record.update(identity=rows, guid=rows[-1][1])
    os.unshare(os.CLONE_NEWNS)
    command('/usr/bin/mount', '--make-rprivate', '/')
    with mounted(point) as folder:
        reference = samples(folder)
    record['reference'] = digest(sorted(reference.items()))
    require(scan() == rows)
    name = pool + '/qishu_drill_' + secrets.token_hex(12)
    token = secrets.token_hex(24)
    record['leftover'] = name
    save(record)
    props = ['readonly=on', 'canmount=noauto', 'mountpoint=legacy',
             'sharenfs=off', 'sharesmb=off', 'exec=off', 'devices=off',
             'setuid=off', 'qishu:drill=' + token]
    command(ZFS, 'clone', *(arg for prop in props for arg in ('-o', prop)), point, name)
    clone = identity(name, 'filesystem', ',origin,' + ','.join(p.split('=')[0] for p in props),
                     [point] + [p.split('=')[1] for p in props])
    try:
        record.update(clone=clone, marker=token)
        save(record)
        require(scan() == rows)
        with mounted(name) as folder:
            actual = samples(folder)
            record.update(readable=True, samples=len(reference), actual=digest(sorted(actual.items())))
            if reference != actual:
                record['integrity'] = 'mismatch'
                raise ValueError()
            record['integrity'] = 'verified' if reference else 'none'
    finally:
        cleanup(rows + [clone], token)
        # 仅成功读取完整的池根一级清单才能证明候选名已经消失。
        names = command(ZFS, 'list', '-H', '-d', '1', '-t', 'filesystem,volume', '-o', 'name', pool).splitlines()
        require(pool in names and name not in names and scan() == rows)
        record['leftover'] = ''


def run():
    global lock
    os.makedirs(ROOT, mode=0o700, exist_ok=True)
    lock = os.open(ROOT, os.O_DIRECTORY | os.O_NOFOLLOW)
    trusted_directory(lock)
    fcntl.flock(lock, fcntl.LOCK_EX)
    # 每次保留独立记录，后续失败不能覆盖成功或遗留证据。
    previous = []
    if os.path.exists(path):
        old = last_record()
        previous = old['previous']
        if old['leftover']:
            previous = [old['leftover'], *previous][:16]
        os.link(path, path + '.' + secrets.token_hex(12))
    record = dict(version=1, previous=previous, point=point, anchor=config['anchor'], identity=[],
                  invocation=os.environ.get('INVOCATION_ID', ''), guid='', at=time.time_ns() // 1000000,
                  status='unknown', readable=False, samples=0, integrity='unknown', leftover='')
    check_record(record)
    save(record)
    try:
        exercise(record)
        record['status'] = 'verified'
    except OutsideWindow:
        record['status'] = 'outside_window'
    except Exception:
        record['status'] = 'failed'
    record['end'] = time.time_ns() // 1000000
    check_record(record)
    save(record)
    print('outside_window' if record['status'] == 'outside_window' else 'drill_' + record['status'])
    return record['status'] == 'verified'


if __name__ == '__main__':
    try:
        config = json.loads(base64.b64decode(sys.argv[2]))
        dataset, point = config['source'], config['target']
        pool = dataset.split('/')[0]
        path = ROOT + '/' + digest(point)
        if sys.argv[1] == 'run':
            sys.exit(0 if run() else 1)
        preview(sys.argv[1] == 'review')
    except Exception:
        sys.exit(1)
