import fcntl
import time
from contextlib import contextmanager

REPLICAS = '/var/lib/qishu-replication'


def check(ok):
    if not ok:
        raise ValueError()


def trusted(info, mode):
    check(info.st_uid == 0 and stat.S_IMODE(info.st_mode) == mode and
          stat.S_ISREG(info.st_mode) and info.st_nlink == 1)


def check_acl(path):
    check(not {'system.posix_acl_access', 'system.posix_acl_default'}.intersection(os.listxattr(path)))


def owner(job, dataset, point):
    identity = ':'.join([job['poolId'], dataset, *point[:2]])
    path = RECORDS + '/' + hashlib.sha256(identity.encode()).hexdigest()
    try:
        info = os.lstat(path)
    except FileNotFoundError:
        return 'unverified'
    trusted(info, 0o644)
    check_acl(path)
    with open(path) as record:
        value = record.read(160)
    if value != job['timer'] + ' ' + job['id']:
        return 'other'
    if not re.fullmatch('[a-f0-9]{64}', point[2]):
        return 'unverified'
    return ''


def unique(pairs):
    result = dict(pairs)
    check(len(result) == len(pairs))
    return result


def protect_state(state, protected):
    check(isinstance(state, dict) and set(state) <= {'anchor', 'nonce', 'base', 'pending', 'active'})
    check(re.fullmatch('[a-f0-9]{64}', state['anchor']) and
          re.fullmatch('[a-f0-9]{48}([a-f0-9]{24})?', state['nonce']))
    base = state.get('base', {})
    pending = state.get('pending', {})
    check(isinstance(base, dict) and ('base' not in state or base))
    check(isinstance(pending, dict) and ('pending' not in state or pending))
    check(set(pending) <= {'point', 'points', 'done', 'resume'})
    points = pending['points'] if pending else {}
    check(isinstance(points, dict) and (not pending or points))
    names = sorted(base or points)
    check(0 < len(names) <= 128)
    if pending:
        check(sorted(points) == names and re.fullmatch('[A-Za-z0-9_.:-]+', pending['point']))
        check(len(set(points.values())) == len(names))
    for name in names:
        check(re.fullmatch(r'[A-Za-z][A-Za-z0-9_.:-]*(/[A-Za-z0-9_][A-Za-z0-9_.:-]*)*', name))
        check(name == names[0] or name.rpartition('/')[0] in names)
        if base:
            old = base[name]
            check(isinstance(old, dict) and set(old) == {'point', 'guid', 'dataset'})
            check(re.fullmatch('[A-Za-z0-9_.:-]+', old['point']) and old['point'] == base[names[0]]['point'])
            number(old['dataset'])
            protected[number(old['guid'])] = 'baseline'
            protected[name + '@' + old['point']] = 'baseline'
        if pending:
            protected[number(points[name])] = 'pending'
            protected[name + '@' + pending['point']] = 'pending'
    if base:
        for field in ('dataset', 'guid'):
            check(len({v[field] for v in base.values()}) == len(names))
    if not pending:
        check('active' not in state)
        return

    # 按源名称排序逐项执行，只有完成前缀后的第一项可以处于传输或续传中。
    done = pending['done']
    check(isinstance(done, dict) and sorted(done) == names[:len(done)])
    devices = [number(device) for device in done.values()]
    if base:
        check(all(device == base[name]['dataset'] for name, device in done.items()))
        if pending['point'] == base[names[0]]['point']:
            check(all(points[name] == base[name]['guid'] for name in names))
            check(not done and 'active' not in state and 'resume' not in pending)
        else:
            check(set(points.values()).isdisjoint(v['guid'] for v in base.values()))
    if 'active' in state or 'resume' in pending:
        check(len(done) < len(names))
        current = names[len(done)]
        check(state.get('active', current) == current)
        if 'resume' in pending:
            resume = pending['resume']
            check(isinstance(resume, list) and len(resume) == 3 and resume[0] == current)
            devices.append(number(resume[1]))
            check(re.fullmatch('[a-f0-9]{64}', resume[2]))
            check(not base or resume[1] == base[current]['dataset'])
    check(len(set(devices)) == len(devices))


def protections(directory):
    # 复制在持有之前写入 pending。GUID 同时覆盖源端、接收端和改名后的对象。
    protected = {}
    check(os.path.samestat(os.fstat(directory), os.lstat(REPLICAS)))
    check_acl(REPLICAS)
    for key in os.listdir(directory):
        check(re.fullmatch('[a-f0-9]{64}', key))
        trusted(os.stat(key, dir_fd=directory, follow_symlinks=False), 0o600)
        check_acl(REPLICAS + '/' + key)
        with open(REPLICAS + '/' + key) as stream:
            state = json.load(stream, object_pairs_hook=unique)
        protect_state(state, protected)
    return protected


@contextmanager
def replica_lock(execute):
    if execute:
        os.makedirs(REPLICAS, mode=0o700, exist_ok=True)
    try:
        fd = os.open(REPLICAS, os.O_DIRECTORY | os.O_NOFOLLOW)
    except FileNotFoundError:
        if execute:
            raise
        yield None, {}
        return
    try:
        info = os.fstat(fd)
        check(info.st_uid == 0 and stat.S_IMODE(info.st_mode) == 0o700)
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        yield fd, protections(fd)
    finally:
        os.close(fd)


def selection(rules, now, points):
    # 每个数据集独立计算。周期按 UTC 自然边界，空周期不占名额。
    buckets = {key: set() for key in ('hourly', 'daily', 'weekly', 'monthly', 'yearly')}
    keep = {}
    # 延迟销毁的快照可能随最后一个依赖消失，不能占用任何保留名额。
    valid = ((name, point) for name, point in points.items() if point[5] == 'off')
    for i, (name, point) in enumerate(sorted(valid, key=lambda x: int(x[1][1]), reverse=True)):
        created = point[3]
        stamp = datetime.datetime.fromtimestamp(created, datetime.timezone.utc)
        if i < max(1, rules['recent']):
            keep[name] = 'recent' if rules['recent'] else 'last'
        if rules['hours'] and created >= now - rules['hours'] * 3600:
            keep.setdefault(name, 'hours')
        for key, fmt in zip(buckets, ('%Y%m%d%H', '%Y%m%d', '%G%V', '%Y%m', '%Y')):
            period = stamp.strftime(fmt)
            if len(buckets[key]) < rules[key] and period not in buckets[key]:
                buckets[key].add(period)
                keep.setdefault(name, key)
    return keep


def plan(job, now, points, protected, fresh):
    try:
        info = os.lstat(RECORDS)
        check(stat.S_ISDIR(info.st_mode) and not info.st_uid and not info.st_mode & 0o022)
        check_acl(RECORDS)
    except FileNotFoundError:
        check(not fresh)
    result = []
    for item in job['items']:
        ds = item['dataset']
        owned = {}
        for name, point in points.items():
            if name.partition('@')[0] != ds:
                continue
            reason = owner(job, item['id'], point)
            if reason:
                result.append(dict(name=name, action='block', reason=reason))
            else:
                owned[name] = point
        keep = selection(job['retention'], now, owned)
        if fresh:
            new = ds + '@' + fresh[0]
            check(owned[new][:3] == fresh[1][ds] and new in keep)
        for name, (guid, _, _, _, refs, deferred, clones) in owned.items():
            reason = protected.get(guid) or protected.get(name)
            check(re.fullmatch('0|[1-9][0-9]*', refs) and deferred in ('on', 'off') and clones)
            if not reason and refs != '0':
                reason = 'held'
            if not reason and deferred != 'off':
                reason = 'deferred'
            if not reason and clones != '-':
                reason = 'clone'
            action = 'block' if reason else 'keep' if name in keep else 'delete'
            result.append(dict(name=name, action=action, reason=reason or keep.get(name, 'expired')))
    return result


# 与数据集删除相同，在同步上下文检查稳定身份、依赖及本次恢复点，再删除单项。
DESTROY = b"""
local a = (...).argv
for i=1,7,2 do assert(tostring(zfs.get_prop(a[i],"guid"))==a[i+1]) end
assert(tostring(zfs.get_prop(a[5],"createtxg"))==a[9])
assert(tostring(zfs.get_prop(a[7],"createtxg"))==a[10])
assert(zfs.get_prop(a[7],"org.qishu:operation")==a[11])
assert(zfs.get_prop(a[7],"defer_destroy")=="off")
assert(a[5]~=a[7] and zfs.get_prop(a[5],"userrefs")==0)
assert(zfs.get_prop(a[5],"defer_destroy")=="off")
for c in zfs.list.clones(a[5]) do error("clone") end
assert(zfs.sync.destroy(a[5])==0)
"""


def signed(value):
    n = int(value)
    return str(n if n < 2**63 else n - 2**64)


def retain(job, fresh):
    now = int(time.time())
    with replica_lock(bool(fresh)) as (directory, protected):
        points = {}
        inventory(job, None, points)
        rows = plan(job, now, points, protected, fresh)
        if not fresh:
            check(len(rows) <= 2048)
            return rows
        ids = {item['dataset']: item['id'] for item in job['items']}
        pool = job['dataset'].split('/')[0]
        root_id = number(read(job, ZFS, 'get', '-Hp', '-o', 'value', 'guid', pool))
        for row in rows:
            if row['action'] != 'delete':
                continue
            name = row['name']
            ds = name.partition('@')[0]
            new = ds + '@' + fresh[0]
            current = {}
            inventory(job, None, current)
            check(current == points and row in plan(job, now, current, protected, fresh))
            check(protections(directory) == protected)
            code, warning, _ = command(job, ZFS, 'program', '--', pool, '-',
                                       pool, signed(root_id), ds, signed(ids[ds]),
                                       name, signed(points[name][0]), new, signed(points[new][0]),
                                       points[name][1], points[new][1], points[new][2], data=DESTROY)
            check(not code and not warning)
            del points[name]
            after = {}
            inventory(job, None, after)
            check(after == points)
