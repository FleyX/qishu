import base64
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

ROOT = '/var/lib/qishu-replication'
ZFS = '/usr/sbin/zfs'


def require(ok):
    if not ok:
        raise ValueError('conflict')


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()


def window(rule):
    if rule:
        start, end = rule.split('-')
        now = time.strftime('%H:%M')
        if not (start <= now < end if start < end else now >= start or now < end):
            raise RuntimeError('outside_window')


def command(*args):
    window(config['window'])
    return subprocess.check_output([ZFS, *args], stderr=subprocess.DEVNULL,
                                   timeout=30, text=True).strip()


def inventory(root, recursive):
    fields = 'name,guid,type,receive_resume_token,encryption'
    rows = command('list', '-Hp', '-o', fields, '-t', 'filesystem,volume',
                   *(['-r'] if recursive else []), root)
    result = {}
    for row in rows.splitlines():
        name, guid, kind, token, encryption = row.split('\t')
        require(name not in result and int(guid) > 0 and encryption == 'off' and
                re.fullmatch(r'[A-Za-z][A-Za-z0-9_.:/-]*', name))
        result[name] = [guid, kind, token]
    require(root in result)
    return result


def snapshots(name):
    raw = command('list', '-Hpd', '1', '-t', 'snapshot', '-o',
                  'name,guid,createtxg', '-s', 'createtxg', name)
    result = {}
    for line in raw.splitlines():
        full, guid, txg = line.split('\t')
        dataset, snap = full.split('@')
        require(dataset == name and int(guid) > 0 and int(txg) > 0)
        result[snap] = [guid, txg]
    return result


def save(state):
    with tempfile.NamedTemporaryFile(dir=ROOT, delete=False, mode='w') as f:
        json.dump(state, f)
        f.flush()
        os.fsync(f.fileno())
    os.replace(f.name, path)
    os.fsync(directory)


def protect(name):
    tags = [row.split('\t')[1] for row in command('holds', '-H', name).splitlines()]
    if tag not in tags:
        command('hold', tag, name)


def pool_guid(name):
    window(config['window'])
    return subprocess.check_output(['/usr/sbin/zpool', 'get', '-Hp', '-o', 'value',
                                    'guid', name.split('/')[0]], timeout=10,
                                   text=True, stderr=subprocess.DEVNULL).strip()


def scan(state):
    src, dst = config['source'], config['target']
    parent = dst.rsplit('/', 1)[0]
    sources = inventory(src, config['recursive'])
    require(len(sources) <= 128)
    # 只从成功的父级清单判定不存在，不能把读取错误解释为新目标。
    tree = inventory(parent, True)
    targets = {k: v for k, v in tree.items() if k == dst or k.startswith(dst + '/')}
    identity = [src, dst, sources, tree[parent], [
        pool_guid(name) for name in (src, dst)]]
    pools = identity[-1]
    require(int(pools[0]) > 0 and int(pools[1]) > 0 and pools[0] != pools[1])
    anchor = digest(identity)
    require(state.get('anchor', anchor) == anchor and config.get('anchor', anchor) == anchor)
    require(all(v[2] == '-' for v in sources.values()) and tree[parent][2] == '-')
    expected = {dst + name[len(src):] for name in sources}
    require(targets.keys() <= expected)
    base = state.get('base', {})
    pending = state.get('pending', {})
    snaps = {name: snapshots(name) for name in sources}
    if not snaps[src] and not state and not targets:
        return dict(anchor=anchor, items=[], revision='')
    point = pending.get('point') or next(reversed(snaps[src]))
    require(re.fullmatch(r'[A-Za-z0-9_.:-]+', point))
    txg = snaps[src][point][1]
    items = []
    for name in sorted(sources):
        target = dst + name[len(src):]
        guid, created = snaps[name][point]
        require(created == txg)
        old = base.get(name)
        mode = 'full'
        baseline = ''
        current = targets.get(target)
        token = '-'
        if current:
            require(current[1] == sources[name][1])
            token = current[2]
        if old:
            baseline = old['point']
            require(current and current[0] == old['dataset'] and
                    snaps[name][baseline][0] == old['guid'] and
                    int(created) >= int(snaps[name][baseline][1]))
            mode = 'incremental'
        if pending.get('resume', [None])[0] == name:
            require(token != '-')
        if token != '-':
            require(pending.get('resume') == [name, current[0], digest(token)])
            proof = command('send', '-nvt', token)
            fields = dict(re.findall(r'^\s*(toname|toguid|fromguid) = (\S+)$', proof, re.M))
            require(fields['toname'] == name + '@' + point and
                    int(fields['toguid'], 0) == int(guid) and
                    int(fields.get('fromguid', '0'), 0) == (int(old['guid']) if old else 0))
            if old:
                require(snapshots(target)[baseline][0] == old['guid'])
            mode = 'resume'
        elif current:
            received = snapshots(target)
            latest = next(reversed(received))
            if old:
                require(received[baseline][0] == old['guid'])
            if latest == point and received[latest][0] == guid:
                require(old and baseline == point or pending.get('done', {}).get(name) == current[0])
                mode = 'verified'
            else:
                require(old and latest == baseline and baseline != point)
            require(command('get', '-Hp', '-o', 'value', 'written@' + latest, target) == '0')
        else:
            require(not old and name not in pending.get('done', {}))
        items.append(dict(source=name, target=target, point=point, guid=guid,
                          baseline=baseline, mode=mode))
    points = {i['source']: i['guid'] for i in items}
    require(pending.get('points', points) == points)
    return dict(anchor=anchor, items=items, revision=digest([anchor, items, targets, state]))


def transfer(item, state):
    name, target = item['source'], item['target']
    end = name + '@' + item['point']
    start = name + '@' + item['baseline']
    args = ['-i', start, end] if item['baseline'] else [end]
    if item['mode'] == 'resume':
        device, _, token = inventory(target, False)[target]
        require(state['pending']['resume'] == [name, device, digest(token)])
        args = ['-t', token]
    receive = [ZFS, 'receive', '-u', '-s']
    if item['mode'] == 'full':
        prop = 'volmode=none' if inventory(name, False)[name][1] == 'volume' else 'canmount=off'
        receive += ['-o', prop, '-o', 'readonly=on']
    window(config['window'])
    state['active'] = name
    save(state)
    window(config['window'])
    with subprocess.Popen([ZFS, 'send', *args], stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL) as sender:
        window(config['window'])
        with subprocess.Popen([*receive, target], stdin=sender.stdout,
                              stderr=subprocess.DEVNULL) as receiver:
            sender.stdout.close()
            status = receiver.wait()
        failed = sender.wait() or status
    # 失败后只有完整核对回到原始全量或增量起点，才允许后续重新预览。
    if failed:
        current = inventory(target.rsplit('/', 1)[0], True).get(target)
        if not current or current[2] == '-':
            require(item['mode'] in ('full', 'incremental') and item in scan(state)['items'])
            state.pop('active')
            save(state)
            raise RuntimeError('interrupted')
        device, _, token = current
    else:
        device, _, token = inventory(target, False)[target]
    pending = state['pending']
    state.pop('active')
    if failed:
        if token != '-':
            pending['resume'] = [name, device, digest(token)]
            save(state)
        raise RuntimeError('interrupted')
    require(token == '-' and snapshots(target)[item['point']][0] == item['guid'])
    pending['done'][name] = device
    pending.pop('resume', None)
    save(state)


def execute(plan, state):
    items = plan['items']
    state['nonce'] = tag.split(':')[1]
    state['anchor'] = plan['anchor']
    state.setdefault('pending', dict(point=items[0]['point'], done={},
                                     points={i['source']: i['guid'] for i in items}))
    save(state)
    for item in items:
        protect(item['source'] + '@' + item['point'])
    for item in items:
        if item['mode'] != 'verified':
            require(item in scan(state)['items'])
            transfer(item, state)
        protect(item['target'] + '@' + item['point'])
    require(all(i['mode'] == 'verified' for i in scan(state)['items']))
    base = {}
    for i in items:
        base[i['source']] = dict(point=i['point'], guid=i['guid'],
                                  dataset=state['pending']['done'].get(i['source']) or
                                  state['base'][i['source']]['dataset'])
    # 所有后代核实并持久化后才能释放上一轮的专属持有。
    old = state.get('base', {})
    save(dict(anchor=plan['anchor'], nonce=state['nonce'], base=base))
    for i in items:
        last = old.get(i['source'])
        if last and last['point'] != i['point']:
            for side in ('source', 'target'):
                require(snapshots(i[side])[last['point']][0] == last['guid'])
                command('release', tag, i[side] + '@' + last['point'])


def main():
    global config, directory, path, tag
    action = sys.argv[1]
    config = json.loads(base64.b64decode(sys.argv[2]))
    window(config['window'])
    os.umask(0o077)
    if action == 'preview' and not os.path.lexists(ROOT):
        print(json.dumps(scan({})))
        return
    os.makedirs(ROOT, mode=0o700, exist_ok=True)
    directory = os.open(ROOT, os.O_DIRECTORY | os.O_NOFOLLOW)
    info = os.fstat(directory)
    require(info.st_uid == 0 and stat.S_IMODE(info.st_mode) == 0o700)
    fcntl.flock(directory, fcntl.LOCK_EX | fcntl.LOCK_NB)
    key = digest(config['target'])
    path = ROOT + '/' + key
    state = {}
    if os.path.lexists(path):
        info = os.lstat(path)
        require(stat.S_ISREG(info.st_mode) and info.st_uid == 0 and
                info.st_nlink == 1 and stat.S_IMODE(info.st_mode) == 0o600)
        with open(path) as f:
            state = json.load(f)
    tag = 'qishu:' + (state['nonce'] if state else secrets.token_hex(24))
    require('active' not in state)
    plan = scan(state)
    if action == 'preview':
        print(json.dumps(plan))
    else:
        require(plan['items'])
        require(config.get('revision', plan['revision']) == plan['revision'])
        execute(plan, state)
        print('replication_verified')


if __name__ == '__main__':
    try:
        main()
    except RuntimeError as error:
        sys.exit(str(error))
    except Exception:
        sys.exit('replication_conflict_or_unknown')
