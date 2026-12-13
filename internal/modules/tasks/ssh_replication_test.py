# 只模拟原生命令和管道，传输参数先经过真实对端白名单。
import copy
import io
import runpy
from unittest.mock import MagicMock, patch

authorize = runpy.run_path('../../../deploy/replication/peer.py')['authorize']
namespace = 'a' * 24
tag = 'qishu:' + namespace + 'b' * 48
ssh = ['ssh']
saved = []
save = lambda value: saved.append(copy.deepcopy(value))


def denied(fn):
    try:
        fn()
    except (KeyError, ValueError):
        return
    raise AssertionError('unsafe operation')


def unpack(cmd, data=None):
    if cmd[0] == 'ssh':
        assert cmd[1] == 'qishu-v1' and 'secret' not in str(cmd)
        args = json.loads(base64.b64decode(cmd[2]))
        if data:
            assert data == 'secret\n'
            sys.stdin = io.TextIOWrapper(io.BytesIO(data.encode()))
        return authorize(direction, scope, namespace, args)
    return cmd


def query(cmd, **options):
    cmd = unpack(cmd, options.get('input'))
    if not cmd:
        return 'qishu-v1'
    name = cmd[-1]
    if cmd[0].endswith('zpool'):
        assert (name == remote_pool) == (options.get('input', 'local') != 'local')
        return '1' if name == 'a' else '2'
    op = cmd[1]
    if op == 'list' and 'guid,createtxg' in cmd:
        assert cmd[0] == ZFS and not is_remote(name)
        return tree[name][0] + '\t8'
    if op == 'list' and cmd[2] == '-Hp':
        return '\n'.join('\t'.join([key, *row, 'off']) for key, row in tree.items()
                         if key == name or '-r' in cmd and key.startswith(name + '/'))
    if op == 'list':
        return '\n'.join('\t'.join([name + '@' + point, guid, txg])
                         for point, (guid, txg) in points[name].items())
    if op == 'send':
        assert cmd[2:] == ['-nvt', 'secret']
        return 'toname = a/data@next\ntoguid = 110\nfromguid = 100'
    if op == 'holds':
        return ''
    if op in ('hold', 'release'):
        holds.append((op, name))
        return ''
    assert op == 'get'
    return '0'


def pipe(cmd, **options):
    process = MagicMock()
    process.__enter__.return_value = process
    process.wait.return_value = 0
    if options.get('stdout') == subprocess.PIPE:
        assert (cmd[0] == 'ssh') == (direction == 'pull')
        if direction == 'pull' and resume and options['stdin'] == subprocess.PIPE:
            assert unpack(cmd, 'secret\n')[2:] == ['-t', 'secret']
        else:
            assert unpack(cmd)[1] == 'send'
        return process
    assert (cmd[0] == 'ssh') == (direction == 'push')
    args = unpack(cmd)
    assert args[1:4] == ['receive', '-u', '-s'] and '-F' not in args
    target = args[-1]
    source = target.replace('b/copy', 'a/data')
    tree.setdefault(target, [str(30 + len(target)), 'filesystem', '-'])
    if interrupt:
        tree[target][2] = 'secret'
        process.wait.return_value = 1
    else:
        tree[target][2] = '-'
        points.setdefault(target, {})[point] = points[source][point]
    return process


subprocess.check_output = query
subprocess.Popen = pipe
for direction in ('push', 'pull'):
    scope = 'b/copy' if direction == 'push' else 'a/data'
    remote_pool = scope[0]
    peer_identity = digest(direction)
    config = dict(source='a/data', target='b/copy', direction=direction,
                  peer='vault', recursive=True, window='')
    for invalid in (['destroy', scope], ['send', 'other/data@p'],
                    ['receive', '-u', '-s', '-F', scope],
                    ['release', 'qishu:' + 'c' * 72, scope + '@s'],
                    ['send', scope + '@s'] if direction == 'push' else
                    ['receive', '-u', '-s', scope]):
        denied(lambda: authorize(direction, scope, namespace, invalid))
    tree = {'a/data': ['10', 'filesystem', '-'], 'a/data/v': ['11', 'filesystem', '-'],
            'b': ['20', 'filesystem', '-']}
    points = {'a/data': {'s': ['100', '9']}, 'a/data/v': {'s': ['101', '9']}}
    holds = []
    point = 's'
    interrupt = resume = False
    plan = scan({})
    assert [i['mode'] for i in plan['items']] == ['full', 'full']
    local_ids = execute(plan, {})
    with tempfile.TemporaryDirectory() as tmp:
        ROOT = tmp + '/replica'
        record_offsite(plan, local_ids)
        folder = ROOT + '-success'
        before = os.listdir(folder)
        with patch('os.replace', side_effect=ValueError):
            denied(lambda: record_offsite(plan, local_ids))
        assert len(before) == 1 and os.listdir(folder) == before
        with open(folder + '/' + os.listdir(folder)[0]) as f:
            receipt = json.load(f)
        assert receipt['end'] > 0 and len(receipt['keys']) == 2
        pool, local = ('1', 'a/data') if direction == 'push' else ('2', 'b/copy')
        assert receipt['keys'][0] == hashlib.sha256((pool + ':' + tree[local][0] + ':8').encode()).hexdigest()
        previous = tree[local][0]
        tree[local][0] = '999'
        denied(lambda: record_offsite(plan, local_ids))
        tree[local][0] = previous
    assert len(holds) == 4
    state = saved[-1]
    peer_identity = 'replaced'
    denied(lambda: scan(state))
    peer_identity = digest(direction)
    point = 'next'
    points['a/data'][point] = ['110', '10']
    points['a/data/v'][point] = ['111', '10']
    plan = scan(state)
    assert all(i['mode'] == 'incremental' for i in plan['items'])
    interrupt = True
    try:
        execute(plan, state)
    except RuntimeError as error:
        assert str(error) == 'interrupted'
    else:
        raise AssertionError()
    assert not any(op == 'release' for op, name in holds)
    state = saved[-1]
    active = copy.deepcopy(state)
    active['active'] = 'a/data'
    active['pending'].pop('resume', None)
    assert scan(copy.deepcopy(active))['items'][0]['mode'] == 'resume'
    active['active'] = 'other/tree'
    active['pending']['points']['other/tree'] = '110'
    denied(lambda: scan(active))
    tree['b/copy'][2] = 'replaced'
    denied(lambda: scan(state))
    tree['b/copy'][2] = 'secret'
    plan = scan(state)
    assert plan['items'][0]['mode'] == 'resume'
    interrupt = False
    resume = True
    execute(plan, state)
    assert all(i['mode'] == 'verified' for i in scan(saved[-1])['items'])
    assert sum(op == 'release' for op, name in holds) == 4

scoped = runpy.run_path('../../../deploy/replication/peer.py')['scoped_inventory']
parent = 'b\t1\tfilesystem\t-\toff'
target = 'b/copy\t2\tfilesystem\tallowed\toff'
sibling = 'b/copy2\t3\tfilesystem\tsecret\toff'
assert scoped('b/copy', '\n'.join([parent, target, sibling])) == parent + '\n' + target
denied(lambda: scoped('b/copy', parent.replace('-', 'secret')))
