#!/usr/bin/python3 -I
"""由 Helper 管理本机专用密钥，只返回受限公钥行与公开摘要。"""
import base64
import fcntl
import hashlib
import ipaddress
import json
import os
import re
import secrets
import stat
import subprocess
import sys

ROOT = '/etc/qishu-replication'
# 每个 Helper 子进程仅处理一次请求，进入多文件写入阶段后不能推断失败时已恢复。
publishing = False


def check(ok):
    if not ok:
        raise ValueError()


def revision(name):
    if not os.path.lexists(name):
        return 'absent'
    evidence = []
    for file in ('', 'peer', 'hosts', 'key', 'key.pub', 'next', 'next.pub'):
        path = name + ('/' + file if file else '')
        if file and not os.path.lexists(path):
            continue
        info = os.lstat(path)
        check(info.st_uid == 0)
        if file:
            check(stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and
                  stat.S_IMODE(info.st_mode) == 0o600 and info.st_size <= 4096)
        else:
            check(stat.S_ISDIR(info.st_mode) and stat.S_IMODE(info.st_mode) == 0o700)
        evidence.append([file, info.st_dev, info.st_ino, info.st_ctime_ns])
    return hashlib.sha256(json.dumps(evidence).encode()).hexdigest()


def manage(action, name, expected, *params):
    global publishing
    check(os.geteuid() == 0 and re.fullmatch('[a-z][a-z0-9_]{0,31}', name))
    os.umask(0o077)
    creating = action == 'create'
    if creating:
        address, port, user, public, fingerprint, direction, dataset = params
        address = str(ipaddress.ip_address(address))
        check(0 < int(port) < 65536 and re.fullmatch('[a-z][a-z0-9_-]{0,30}', user)
              and user != 'root' and direction in ('push', 'pull'))
        check(re.fullmatch(r'[A-Za-z][A-Za-z0-9_.:-]*(/[A-Za-z0-9_][A-Za-z0-9_.:-]*)*', dataset))
        check(direction != 'push' or '/' in dataset)
        kind, key = public.split()
        blob = base64.b64decode(key, validate=True)
        check(kind == 'ssh-ed25519' and len(blob) == 51 and blob[:19] == b'\x00\x00\x00\x0bssh-ed25519\x00\x00\x00 ' and
              fingerprint == 'SHA256:' + base64.b64encode(hashlib.sha256(blob).digest()).decode().rstrip('='))
    if not expected and creating and not os.path.lexists(ROOT):
        return 'absent'
    if creating and expected == 'absent':
        os.makedirs(ROOT, mode=0o700, exist_ok=True)
    directory = os.open(ROOT, os.O_DIRECTORY | os.O_NOFOLLOW)
    info = os.fstat(directory)
    check(info.st_uid == 0 and stat.S_IMODE(info.st_mode) == 0o700)
    fcntl.flock(directory, fcntl.LOCK_EX | fcntl.LOCK_NB)
    os.chdir(directory)
    current = revision(name)
    status = 'absent'
    if current != 'absent':
        active = os.path.isfile(name + '/key')
        pending = os.path.isfile(name + '/next')
        status = 'rotating' if pending and active else 'candidate' if pending else 'active' if active else 'incomplete'
        if (not os.path.isfile(name + '/peer') or not os.path.isfile(name + '/hosts')
                or active != os.path.isfile(name + '/key.pub')
                or pending != os.path.isfile(name + '/next.pub')):
            status = 'incomplete'
    if not expected and status == 'incomplete':
        return status + ':' + current
    check(creating == (current == 'absent') and status != 'incomplete')
    if not expected:
        return status + ':' + current
    check(current == expected)
    if creating:
        os.mkdir(name)
        publishing = True
        with open(name + '/hosts', 'x') as f:
            f.write('qishu-peer ssh-ed25519 ' + key + '\n')
        with open(name + '/peer', 'x') as f:
            json.dump(dict(address=address, port=int(port), user=user, direction=direction,
                           dataset=dataset, namespace=secrets.token_hex(12)), f)
    os.chdir(name)
    with open('peer') as f:
        peer = json.load(f)
    check(peer['direction'] in ('push', 'pull') and re.fullmatch('[a-f0-9]{24}', peer['namespace']))
    check(re.fullmatch(r'[A-Za-z][A-Za-z0-9_.:-]*(/[A-Za-z0-9_][A-Za-z0-9_.:-]*)*', peer['dataset']))
    check(re.fullmatch('[a-z][a-z0-9_-]{0,30}', peer['user']) and peer['user'] != 'root')
    check(str(ipaddress.ip_address(peer['address'])) == peer['address'] and 0 < peer['port'] < 65536)
    if action in ('create', 'rotate'):
        check(not os.path.lexists('next') and not os.path.lexists('next.pub'))
        check(creating or os.path.isfile('key'))
        publishing = True
        subprocess.run(['/usr/bin/ssh-keygen', '-q', '-t', 'ed25519', '-N', '', '-C', '',
                        '-f', 'next'], stdin=subprocess.DEVNULL, check=True)
        os.chmod('next.pub', 0o600)
    if action in ('create', 'rotate', 'public'):
        with open('next.pub') as f:
            line = f.read().strip()
            check(re.fullmatch('ssh-ed25519 [A-Za-z0-9+/]{68}', line))
            return ('restrict,command="/usr/local/libexec/qishu-peer.py {direction} {dataset} {namespace}" '.format(**peer) + line)
    elif action == 'unlink':
        os.rename('../' + name, '../.disabled-' + name + '-' + secrets.token_hex(8))
    elif action in ('test', 'activate'):
        key = 'next' if action == 'activate' else 'key'
        check(os.path.isfile(key) and os.path.isfile(key + '.pub'))
        reply = subprocess.run([
            '/usr/bin/ssh', '-F', '/dev/null', '-T', '-oBatchMode=yes',
            '-oIdentitiesOnly=yes', '-oIdentityAgent=none', '-oPreferredAuthentications=publickey',
            '-oStrictHostKeyChecking=yes', '-oUpdateHostKeys=no', '-oHostKeyAlias=qishu-peer',
            '-oGlobalKnownHostsFile=/dev/null', '-oUserKnownHostsFile=' + os.getcwd() + '/hosts',
            '-oHostKeyAlgorithms=ssh-ed25519', '-i', os.getcwd() + '/' + key,
            '-p', str(peer['port']), '-l', peer['user'], peer['address'],
            'qishu-v1', base64.b64encode(b'["probe"]').decode()],
            timeout=10, stdin=subprocess.DEVNULL, capture_output=True)
        if reply.returncode:
            if b'Host key verification failed' in reply.stderr:
                sys.exit(21)
            if b'Permission denied' in reply.stderr:
                sys.exit(22)
            sys.exit(23)
        check(reply.stdout == b'qishu-v1\n')
        if action == 'test':
            return 'peer_verified'
        os.replace('next', 'key')
        publishing = True
        os.replace('next.pub', 'key.pub')
    else:
        raise ValueError()


if __name__ == '__main__':
    try:
        print(manage(*json.load(sys.stdin)) or '')
    except Exception:
        sys.exit(24 if publishing else 1)
