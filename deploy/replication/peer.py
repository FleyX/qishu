#!/usr/bin/python3 -I
"""受限 SSH 强制命令。方向和范围只来自管理员固定的参数。"""
import base64
import json
import os
import re
import subprocess
import sys

ZFS = '/usr/sbin/zfs'
POOL = '/usr/sbin/zpool'


def check(ok):
    if not ok:
        raise ValueError()


def authorize(direction, root, namespace, args):
    check(direction in ('push', 'pull') and re.fullmatch('[a-f0-9]{24}', namespace))
    push = direction == 'push'
    parent = root.rsplit('/', 1)[0]
    check(not push or parent != root)
    check(all(type(x) is str for x in args))

    def dataset(name):
        return (name == root or name.startswith(root + '/')) and re.fullmatch(
            r'[A-Za-z][A-Za-z0-9_.:-]*(/[A-Za-z0-9_][A-Za-z0-9_.:-]*)*', name)

    def snapshot(name):
        path, _, point = name.partition('@')
        return dataset(path) and re.fullmatch(r'[A-Za-z0-9_.:-]+', point)

    if args == ['probe']:
        return []
    if args == ['pool', root.split('/')[0]]:
        return [POOL, 'get', '-Hp', '-o', 'value', 'guid', args[1]]
    op, name = args[0], args[-1]
    inventory = ['list', '-Hp', '-o', 'name,guid,type,receive_resume_token,encryption',
                 '-t', 'filesystem,volume']
    if args[:-1] in (inventory, inventory + ['-r']):
        check(dataset(name) or push and name == parent and args[-2] == '-r')
    elif args[:-1] == ['list', '-Hpd', '1', '-t', 'snapshot', '-o',
                       'name,guid,createtxg', '-s', 'createtxg']:
        check(dataset(name))
    elif args[:-1] == ['holds', '-H']:
        check(snapshot(name))
    elif op in ('hold', 'release') and len(args) == 3:
        check(snapshot(name) and re.fullmatch('qishu:' + namespace + '[a-f0-9]{48}', args[1]))
    elif push and args[:4] == ['get', '-Hp', '-o', 'value'] and len(args) == 6:
        check(dataset(name) and re.fullmatch(r'written@[A-Za-z0-9_.:-]+', args[4]))
    elif push and op == 'receive':
        check(dataset(name) and args[1:3] == ['-u', '-s'])
        check(args[3:-1] in ([], ['-o', 'canmount=off', '-o', 'readonly=on'],
                             ['-o', 'volmode=none', '-o', 'readonly=on']))
        check(len(args) >= 4)
    elif not push and op == 'send':
        if args[1:] in (['-t'], ['-nvt']):
            token = sys.stdin.buffer.readline(65537).decode().rstrip('\n')
            check(re.fullmatch('[A-Za-z0-9_-]{1,65535}', token))
            proof = subprocess.check_output([ZFS, 'send', '-nvt', token], timeout=15,
                                            stderr=subprocess.DEVNULL, text=True)
            check(snapshot(re.search(r'^\s*toname = (\S+)$', proof, re.M)[1]))
            args = [*args, token]
        else:
            check(snapshot(name) and (len(args) == 2 or len(args) == 4 and
                  args[1] == '-i' and snapshot(args[2]) and
                  args[2].split('@')[0] == name.split('@')[0]))
    else:
        raise ValueError()
    return [ZFS, *args]


def scoped_inventory(root, rows):
    # 父级仅用于核实身份与完整读取，存在中断时停止，避免转发其令牌。
    parent = root.rsplit('/', 1)[0]
    result = []
    for row in rows.splitlines():
        name, guid, kind, token, encryption = row.split('\t')
        if name == parent:
            check(token == '-')
        elif name != root and not name.startswith(root + '/'):
            continue
        result.append(row)
    return '\n'.join(result)


if __name__ == '__main__':
    try:
        original = os.environ['SSH_ORIGINAL_COMMAND']
        os.environ.clear()
        os.environ.update(PATH='/usr/sbin:/usr/bin', LC_ALL='C')
        check(os.getuid() != 0 and original.startswith('qishu-v1 ') and len(original) < 4096)
        request = json.loads(base64.b64decode(original[9:], validate=True))
        check(type(request) is list)
        command = authorize(*sys.argv[1:], request)
        if (command and command[:2] == [ZFS, 'list'] and sys.argv[1] == 'push'
                and command[-1] == sys.argv[2].rsplit('/', 1)[0]):
            rows = subprocess.check_output(command, timeout=25, stderr=subprocess.DEVNULL, text=True)
            print(scoped_inventory(sys.argv[2], rows))
            sys.exit(0)
        if command:
            os.execv(command[0], command)
        print('qishu-v1')
    except Exception:
        sys.exit(1)
