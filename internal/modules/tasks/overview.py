# 与演练执行器共用 v1 校验和目录信任边界，归档硬链接也须逐份核实。
def overview():
    global pool, dataset, point
    try:
        directory = os.open(ROOT, os.O_DIRECTORY | os.O_NOFOLLOW)
    except FileNotFoundError:
        return [], False
    latest, success, partial = {}, {}, False
    try:
        trusted_directory(directory)
        fcntl.flock(directory, fcntl.LOCK_SH | fcntl.LOCK_NB)
        with os.scandir(directory) as entries:
            for index, entry in enumerate(entries):
                if index >= 4096:
                    return [], True
                try:
                    require(re.fullmatch('[0-9a-f]{64}(?:[.][0-9a-f]{24})?', entry.name))
                    fd = os.open(entry.name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=directory)
                    with os.fdopen(fd) as f:
                        info = os.fstat(fd)
                        require(stat.S_ISREG(info.st_mode) and info.st_uid == 0 and
                                stat.S_IMODE(info.st_mode) == 0o600 and info.st_size <= 32768)
                        r = json.load(f, object_pairs_hook=unique_object)
                    point = r['point']
                    require(entry.name[:64] == digest(point) and len(point) <= 255)
                    dataset, short = point.split('@')
                    pool = dataset.split('/')[0]
                    require(re.fullmatch('[A-Za-z][A-Za-z0-9_.:-]*(/[A-Za-z0-9_][A-Za-z0-9_.:-]*)*', dataset))
                    require(re.fullmatch('[a-zA-Z0-9_][a-zA-Z0-9_.:-]*', short))
                    check_record(r)
                    record = {k: r[k] for k in ('point','at','status','identity','integrity','samples','readable')}
                    record['end'] = r.get('end', 0)
                    if point not in latest or record['at'] > latest[point]['at']:
                        latest[point] = record
                    if record['status'] == 'verified' and (point not in success or record['end'] > success[point]['end']):
                        success[point] = record
                except Exception:
                    partial = True
    finally:
        os.close(directory)
    records = []
    for name in sorted(latest, key=lambda k: (-latest[k]['at'], k)):
        records.append(latest[name])
        if name in success and latest[name] != success[name]:
            records.append(success[name])
    return records, partial


records, partial = overview()
print(json.dumps(dict(drills=records, partial=partial)))
