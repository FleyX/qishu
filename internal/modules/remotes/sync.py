# 独立任务只依赖系统 Python 和 Rclone，不从面板取凭据。
import contextlib, base64, datetime, fcntl, hashlib, json, os, pwd, grp, re, stat, subprocess, sys

def require(condition):
    if not condition:
        raise ValueError()

def digest(data):
    return hashlib.sha256(data).hexdigest()

def window(job):
    if job.get('window'):
        start, end = job['window'].split('-')
        now = datetime.datetime.now().strftime('%H:%M')
        if not (start <= now < end if start < end else now >= start or now < end):
            sys.exit('outside_window')

def external_config(raw, name):
    # 按节读取白名单，拒绝未知选项，尤其不能把命令、文件路径或其他连接带给 Rclone。
    section = None
    fields = {}
    found = False
    for line in raw.decode().split('\n'):
        line = line.strip()
        if not line or line.startswith(('#', ';')):
            continue
        if line.startswith('['):
            require(line.endswith(']'))
            section = line[1:-1]
            if section == name:
                require(not found)
                found = True
        elif section == name:
            key, sep, value = line.partition('=')
            key = key.strip()
            require(sep and key not in fields and value.strip())
            fields[key] = value.strip()
    provider = fields.get('type')
    require(provider in ('box', 'dropbox', 'drive', 'onedrive'))
    allowed = {'type', 'token'}
    if provider == 'onedrive':
        allowed.update(('drive_type', 'drive_id'))
        require(fields.get('drive_type') in ('personal', 'business', 'documentLibrary'))
        require(re.fullmatch(r'[a-zA-Z0-9._!-]{1,256}', fields.get('drive_id', '')))
    require(fields.keys() == allowed)
    token = json.loads(fields['token'])
    require(isinstance(token, dict) and token.get('token_type', '').lower() == 'bearer')
    require(set(token) == {'access_token', 'refresh_token', 'token_type', 'expiry'})
    require(all(isinstance(v, str) and v and v.isprintable() for v in token.values()))
    fields['token'] = json.dumps(token, separators=(',', ':'))
    fields.pop('type')
    return ('[' + name + ']\ntype = ' + provider + '\n' + ''.join(k + ' = ' + fields[k] + '\n' for k in sorted(fields))).encode()

def sync_account():
    account = pwd.getpwnam('qishu-sync')
    uid, gid = account.pw_uid, account.pw_gid
    require(uid > 0 and gid > 0 and account.pw_shell in ('/sbin/nologin','/usr/sbin/nologin'))
    require(pwd.getpwuid(uid) == account and account.pw_name == 'qishu-sync')
    group = grp.getgrgid(gid)
    require(group.gr_name == 'qishu-sync' and not set(group.gr_mem) - {'qishu-sync'})
    require([a for a in pwd.getpwall() if a.pw_uid == uid or a.pw_gid == gid] == [account])
    return account

def prepare(job):
    window(job)
    account = sync_account()
    if job.get('external'):
        path = '/etc/rclone.conf'
    else:
        directory = '/etc/qishu-remotes'
        st = os.lstat(directory)
        require(st.st_uid == 0 and st.st_mode == stat.S_IFDIR | 0o700)
        path = directory + '/' + job['name'] + '.conf'
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    st = os.fstat(fd)
    require(st.st_uid == 0 and st.st_nlink == 1 and st.st_mode == stat.S_IFREG | 0o600 and st.st_size <= 1048576)
    # 锁随独立任务进程退出释放，不把原始配置描述符传给子进程。
    fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    with os.fdopen(fd, 'rb', closefd=False) as f:
        raw = f.read(1048577)
    require(len(raw) == st.st_size)
    if job.get('external'):
        body = external_config(raw, job['name'])
    else:
        marker, body = raw.split(b'\n', 1)
        require(marker == b'# qishu ' + digest(body).encode())
        require(body.startswith(('[' + job['name'] + ']\ntype = ').encode()))
    # 凭据轮换可沿用计划，端点和账户变化需要重新确认。
    endpoint = digest(b'\n'.join(line for line in body.splitlines() if not line.startswith((b'pass = ', b'token = ', b'secret_access_key = '))))
    for parent in ['/srv', '/srv/qishu-sync']:
        st = os.lstat(parent)
        require(st.st_uid == 0 and stat.S_ISDIR(st.st_mode) and not st.st_mode & 0o022)
    os.setgroups([])
    os.setgid(account.pw_gid)
    os.setuid(account.pw_uid)
    require(os.getresuid() == (account.pw_uid,)*3 and os.getresgid() == (account.pw_gid,)*3 and not os.getgroups())
    return body, endpoint

def execute(job, body, endpoint, preview):
    with contextlib.ExitStack() as stack:
        transfer(job, body, endpoint, preview, stack)

def transfer(job, body, endpoint, preview, stack):
    window(job)
    local = job['local']
    root = os.open(local, os.O_DIRECTORY | os.O_NOFOLLOW)
    stack.callback(os.close,root)
    fcntl.flock(root, fcntl.LOCK_EX | fcntl.LOCK_NB)
    st = os.fstat(root)
    require(st.st_uid == os.getuid() and not st.st_mode & 0o022)
    identity = [os.getuid(), os.getgid(), st.st_dev, st.st_ino, endpoint]
    if 'identity' in job:
        require(identity == job['identity'][:5])
    # 禁止子挂载、链接和特殊文件把范围扩展到授权目录之外。
    with open('/proc/self/mountinfo') as mounts:
        require(not any(line.split()[4].startswith(local + '/') for line in mounts))
    def failed(error):
        raise error
    for base, dirs, files in os.walk(local, onerror=failed):
        for name in dirs + files:
            s = os.lstat(os.path.join(base, name))
            require(s.st_uid == os.getuid() and not s.st_mode & 0o022)
            require(s.st_dev == st.st_dev and (stat.S_ISDIR(s.st_mode) or stat.S_ISREG(s.st_mode) and s.st_nlink == 1))
    config = os.memfd_create('remote')
    stack.callback(os.close,config)
    require(os.write(config, body) == len(body))
    def run(*args, logs=False, data=None):
        window(job)
        cmd = ['/usr/bin/rclone', '--config', '/proc/self/fd/'+str(config), '--ask-password=false',
               '--retries=1', '--low-level-retries=1', '--use-json-log', *args]
        p = subprocess.run(cmd, env={'HOME':'/nonexistent','LANG':'C'}, pass_fds=(config,root),
                           input=data, stdout=subprocess.PIPE, stderr=subprocess.PIPE if logs else subprocess.DEVNULL)
        if p.returncode:
            sys.exit('remote_or_io_failure')
        return p.stderr.splitlines() if logs else json.loads(p.stdout) if p.stdout else None
    remote = job['name'] + ':' + job['path']
    def remote_id():
        info = run('lsjson','--stat',remote)
        require(info['IsDir'])
        value = info.get('ID', '')
        # 仅允许具有独立目录 ID 的服务作为下载 Sync 源。路径或非空清单均不能证明身份。
        identified = any(b'\ntype = ' + p + b'\n' in body for p in (b'drive', b'onedrive', b'box', b'dropbox'))
        if job['direction'] == 'download' and job['mode'] == 'sync':
            require(identified)
        if identified:
            require(isinstance(value, str) and value.strip())
        return value
    identity.append(remote_id())
    if 'identity' in job:
        require(identity == job['identity'])
    src, dst = '/proc/self/fd/'+str(root), remote
    if job['direction'] == 'download':
        src, dst = dst, src
    def listing(path):
        entries = run('lsjson','-R','--files-only',path)
        result = {}
        for entry in entries:
            key = entry['Path']
            require('\n' not in key and '\r' not in key and '\x00' not in key)
            require(key and key not in result and not set(key.split('/')).intersection({'','.','..'}))
            result[key] = [entry['Size'],entry['ModTime'],entry.get('ID')]
        return result
    source = listing(src)
    if not source:
        sys.exit('empty_source')
    target = listing(dst)
    snapshot = digest(json.dumps([identity,source,target],sort_keys=True).encode())
    extra = target.keys() - source.keys() if job['mode'] == 'sync' else set()
    if preview or extra:
        deletions = set()
        counts = dict(added=0, overwritten=0, deleted=0)
        for line in run(job['mode'],src,dst,'--dry-run',logs=True):
            event = json.loads(line)
            op = event.get('skipped')
            if op == 'copy':
                counts['overwritten' if event['object'] in target else 'added'] += 1
            elif op == 'delete':
                deletions.add(event['object'])
                counts['deleted'] += 1
            elif op:
                require(op in ('set modification time','remove directory','make directory'))
        # 大小写折叠、名称规范化等导致原生判断与精确路径不一致时阻断。
        require(deletions == extra)
    require(remote_id() == identity[-1])
    if preview:
        print(json.dumps(dict(identity=identity,snapshot=snapshot,**counts)))
        return
    require(not job.get('snapshot') or job['snapshot'] == snapshot)
    require(listing(src) == source)
    # 分开复制和删除，避免第二次遍历遇到空源时把整个目标误判为待删除。
    run('copy',src,dst,'--check-first')
    require(listing(src) == source)
    if extra:
        run('check',src,dst,'--one-way')
        current = listing(dst)
        require(all(current.get(k) == target[k] for k in extra))
        require(listing(src) == source)
        require(remote_id() == identity[-1])
        run('delete',dst,'--files-from-raw','-',data=('\n'.join(sorted(extra))+'\n').encode())
    run('check',src,dst,*(['--one-way'] if job['mode']=='copy' else []))

if __name__ == '__main__':
    try:
        job = json.loads(base64.b64decode(sys.argv[1]))
        execute(job, *prepare(job), sys.argv[2]=='preview')
    except Exception:
        sys.exit('identity_or_io_failure')
