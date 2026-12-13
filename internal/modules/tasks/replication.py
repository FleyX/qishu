import base64
import fcntl
import hashlib
import json
import ipaddress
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


CREDENTIALS = '/etc/qishu-replication'
ssh = []
remote_pool = ''
peer_identity = ''
namespace = ''


def connect():
    global ssh, remote_pool, peer_identity, namespace, credential_lock
    name = config.get('peer')
    if not name:
        require(not config.get('direction'))
        return
    require(re.fullmatch('[a-z][a-z0-9_]{0,31}', name))
    credential_lock = os.open(CREDENTIALS, os.O_DIRECTORY | os.O_NOFOLLOW)
    fcntl.flock(credential_lock, fcntl.LOCK_SH | fcntl.LOCK_NB)
    folder = CREDENTIALS + '/' + name
    for path in (CREDENTIALS, folder, folder + '/key', folder + '/key.pub', folder + '/hosts', folder + '/peer'):
        info = os.lstat(path)
        require(info.st_uid == 0 and (stat.S_ISDIR(info.st_mode) and
                stat.S_IMODE(info.st_mode) == 0o700 if path in (CREDENTIALS, folder)
                else stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and
                stat.S_IMODE(info.st_mode) == 0o600))
    # 激活需依次发布私钥和公钥，残缺配对不能继续调度。
    require(os.path.lexists(folder + '/next') == os.path.lexists(folder + '/next.pub'))
    with open(folder + '/peer') as f:
        peer = json.load(f)
    direction = config['direction']
    require(direction in ('push', 'pull'))
    dataset = config['target' if direction == 'push' else 'source']
    require(peer['direction'] == direction and peer['dataset'] == dataset)
    require(peer['user'] != 'root' and re.fullmatch('[a-z][a-z0-9_-]{0,30}', peer['user']))
    require(str(ipaddress.ip_address(peer['address'])) == peer['address'] and 0 < peer['port'] < 65536)
    namespace = peer['namespace']
    require(re.fullmatch('[a-f0-9]{24}', namespace))
    remote_pool = dataset.split('/')[0]
    with open(folder + '/hosts') as f:
        peer_identity = digest([name, peer, f.read()])
    ssh = ['/usr/bin/ssh', '-F', '/dev/null', '-T', '-oBatchMode=yes',
           '-oIdentitiesOnly=yes', '-oIdentityAgent=none', '-oPreferredAuthentications=publickey',
           '-oStrictHostKeyChecking=yes', '-oUpdateHostKeys=no', '-oHostKeyAlias=qishu-peer',
           '-oGlobalKnownHostsFile=/dev/null', '-oUserKnownHostsFile=' + folder + '/hosts',
           '-oHostKeyAlgorithms=ssh-ed25519', '-oConnectTimeout=5', '-oServerAliveInterval=10',
           '-oServerAliveCountMax=2', '-i', folder + '/key', '-p', str(peer['port']),
           '-l', peer['user'], peer['address']]
    try:
        require(command('probe') == 'qishu-v1')
    except (ValueError, subprocess.SubprocessError):
        raise RuntimeError('replication_peer_failed') from None


def remote(*args):
    return [*ssh, 'qishu-v1', base64.b64encode(json.dumps(args).encode()).decode()]


def is_remote(name):
    return remote_pool and name.split('/')[0].split('@')[0] == remote_pool


def command(*args):
    window(config['window'])
    data = None
    cmd = [ZFS, *args]
    if args[0] == 'probe' or is_remote(args[-1]):
        cmd = remote(*args)
    elif args[:2] == ('send', '-nvt') and config.get('direction') == 'pull':
        cmd = remote('send', '-nvt')
        data = args[-1] + '\n'
    return subprocess.check_output(cmd, input=data, stderr=subprocess.DEVNULL,
                                   timeout=30, text=True).strip()


def inventory(root, recursive):
    fields = 'name,guid,type,receive_resume_token,encryption'
    rows = command('list', '-Hp', '-o', fields, '-t', 'filesystem,volume',
                   *(['-r'] if recursive else []), root)
    result = {}
    for row in rows.splitlines():
        name, guid, kind, token, encryption = row.split('\t')
        require((name == root or recursive and name.startswith(root + '/')) and
                name not in result and guid.isdecimal() and int(guid) > 0 and
                kind in ('filesystem', 'volume') and encryption == 'off' and
                re.fullmatch(r'[A-Za-z][A-Za-z0-9_.:-]*(/[A-Za-z0-9_][A-Za-z0-9_.:-]*)*', name))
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
        require(dataset == name and snap not in result and guid.isdecimal() and
                int(guid) > 0 and int(txg) > 0)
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
    if is_remote(name):
        return command('pool', remote_pool)
    return subprocess.check_output(['/usr/sbin/zpool', 'get', '-Hp', '-o', 'value',
                                    'guid', name.split('/')[0]], timeout=10,
                                   text=True, stderr=subprocess.DEVNULL).strip()


def scan(state, local_ids=None):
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
    anchor = digest([identity, peer_identity, config["recursive"]] if ssh else identity)
    require(state.get('anchor', anchor) == anchor and config.get('anchor', anchor) == anchor)
    require(all(v[2] == '-' for v in sources.values()) and tree[parent][2] == '-')
    expected = {dst + name[len(src):] for name in sources}
    require(targets.keys() <= expected)
    if 'active' in state:
        # SSH 断线时可能无法即时读取令牌。仅恢复原批次且具备原生中断证据的项。
        require(ssh and state.get('anchor') == anchor and state['active'] in sources and state['active'] in state['pending']['points'])
        source = state['active']
        target = config['target'] + source[len(config['source']):]
        device, _, token = targets[target]
        require(token != '-' and source not in state['pending']['done'])
        # 首次全量没有已知接收数据集身份，丢失中断记录后不能据后来出现的同名目标续传。
        previous = state['pending'].get('resume')
        if previous:
            require(previous == [source, device, digest(token)])
        else:
            require(state['base'][source]['dataset'] == device)
        state['pending']['resume'] = [source, device, digest(token)]
        del state['active']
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
        # 只有整批通过最后一次核对，调用方才会消费这里捕获的本机身份。
        if local_ids is not None and ssh:
            if config['direction'] == 'push':
                local_ids[name] = (pools[0], sources[name][0])
            else:
                local_ids[target] = (pools[1], current[0])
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
    send = [ZFS, 'send', *args]
    receive.append(target)
    resume_input = False
    if is_remote(name):
        resume_input = args[0] == '-t'
        send = remote('send', '-t') if resume_input else remote('send', *args)
    if is_remote(target):
        receive = remote(*receive[1:])
    with subprocess.Popen(send, stdin=subprocess.PIPE if resume_input else subprocess.DEVNULL,
                          stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL) as sender:
        window(config['window'])
        if resume_input:
            sender.stdin.write((token + '\n').encode())
            sender.stdin.close()
        with subprocess.Popen(receive, stdin=sender.stdout, stdout=subprocess.DEVNULL,
                              stderr=subprocess.DEVNULL) as receiver:
            sender.stdout.close()
            status = receiver.wait()
        failed = sender.wait() or status
    # 失败后只有完整核对回到原始全量或增量起点，才允许后续重新预览。
    if failed:
        current = inventory(target.rsplit('/', 1)[0], True).get(target)
        if not current or current[2] == '-':
            # 两进程已退出，仅本次核对忽略执行中标记，核对失败时持久化状态保持不变。
            finished = state.copy()
            del finished['active']
            require(item['mode'] in ('full', 'incremental') and item in scan(finished)['items'])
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
    local_ids = {}
    require(all(i['mode'] == 'verified' for i in scan(state, local_ids)['items']))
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

    return local_ids


def record_offsite(plan, local_ids):
    # 仅实际传输过的批次更新成功时间，重复检查同一基线不延长保护期限。
    if not ssh or all(i['mode'] == 'verified' for i in plan['items']):
        return
    side = 'source' if config['direction'] == 'push' else 'target'
    pool = pool_guid(config[side])
    keys = []
    for item in plan['items']:
        name = item[side]
        guid, txg = command('list', '-Hp', '-o', 'guid,createtxg', name).split('\t')
        require(all(re.fullmatch('[1-9][0-9]{0,19}', n) for n in (pool, guid, txg)))
        require(local_ids[name] == (pool, guid))
        keys.append(hashlib.sha256(':'.join((pool, guid, txg)).encode()).hexdigest())
    require(len(set(keys)) == len(keys))
    root = ROOT + '-success'
    os.makedirs(root, mode=0o700, exist_ok=True)
    fd = os.open(root, os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        info = os.fstat(fd)
        require(info.st_uid == 0 and stat.S_IMODE(info.st_mode) == 0o700)
        fcntl.flock(fd, fcntl.LOCK_EX)
        name = '.offsite-' + secrets.token_hex(16) + '.tmp'
        tmp = os.open(name, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600, dir_fd=fd)
        try:
            with os.fdopen(tmp, 'w') as f:
                json.dump(dict(keys=keys, end=time.time_ns() // 1000000), f)
                f.flush()
                os.fsync(f.fileno())
            os.replace(name, digest(keys), src_dir_fd=fd, dst_dir_fd=fd)
            os.fsync(fd)
        finally:
            try:
                os.unlink(name, dir_fd=fd)
            except FileNotFoundError:
                pass
    finally:
        os.close(fd)


def main():
    global config, directory, path, tag
    action = sys.argv[1]
    config = json.loads(base64.b64decode(sys.argv[2]))
    window(config['window'])
    os.umask(0o077)
    try:
        connect()
    except (OSError, KeyError, ValueError):
        raise RuntimeError('replication_peer_failed') from None
    if action == 'preview' and not os.path.lexists(ROOT):
        print(json.dumps(scan({})))
        return
    os.makedirs(ROOT, mode=0o700, exist_ok=True)
    directory = os.open(ROOT, os.O_DIRECTORY | os.O_NOFOLLOW)
    info = os.fstat(directory)
    require(info.st_uid == 0 and stat.S_IMODE(info.st_mode) == 0o700)
    fcntl.flock(directory, fcntl.LOCK_EX | fcntl.LOCK_NB)
    key = digest([config['peer'], config['target']] if config.get('direction') == 'push' else config['target'])
    path = ROOT + '/' + key
    state = {}
    if os.path.lexists(path):
        info = os.lstat(path)
        require(stat.S_ISREG(info.st_mode) and info.st_uid == 0 and
                info.st_nlink == 1 and stat.S_IMODE(info.st_mode) == 0o600)
        with open(path) as f:
            state = json.load(f)
    tag = 'qishu:' + (state['nonce'] if state else namespace + secrets.token_hex(24))
    plan = scan(state)
    if action == 'preview':
        print(json.dumps(plan))
    else:
        require(plan['items'])
        require(config.get('revision', plan['revision']) == plan['revision'])
        local_ids = execute(plan, state)
        record_offsite(plan, local_ids)
        print('replication_verified')


if __name__ == '__main__':
    try:
        main()
    except RuntimeError as error:
        sys.exit(str(error))
    except Exception:
        sys.exit('replication_conflict_or_unknown')
