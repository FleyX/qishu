# 仅由 Helper 嵌入执行。凭据与内部基线通过标准输入传递。
import hashlib
import json
import os
import pwd
import sys
from samba.credentials import Credentials
from samba.dcerpc import samr
from samba.samba3 import param, passdb

action, target, uid = sys.argv[1:]
lp = param.get_context()
lp.load("/etc/samba/smb.conf")
if (lp.server_role() != "ROLE_STANDALONE" or lp.get("passdb backend") != "tdbsam"
        or lp.get("private dir") != "/var/lib/samba/private"
        or lp.get("username map") or lp.get("username map script")
        or lp.get("add user script") or lp.get("delete user script")
        or lp.get("unix charset") != "UTF-8"):
    sys.exit(1)
db = passdb.PDB("tdbsam")
domain = str(passdb.get_global_sam_sid())
stat = os.stat("/var/lib/samba/private/passdb.tdb")
baseline = hashlib.sha256(str((domain, stat.st_dev, stat.st_ino)).encode()).hexdigest()


def describe(user):
    if (user.username != user.username.lower() or user.nt_username not in ("", user.username)
            or not str(user.user_sid).startswith(domain + "-")
            or user.acct_ctrl & ~samr.ACB_PWNOEXP not in (samr.ACB_NORMAL, samr.ACB_NORMAL | samr.ACB_DISABLED)
            or (not user.nt_passwd and not user.acct_ctrl & samr.ACB_DISABLED)):
        return {"state": "unknown"}
    revision = hashlib.sha256(baseline.encode() + str(user.user_sid).encode() + (user.nt_passwd or b"")
                              + str((user.acct_ctrl, user.pass_last_set_time)).encode()).hexdigest()
    return {"state": "disabled" if user.acct_ctrl & samr.ACB_DISABLED else "enabled",
            "revision": revision}


if action == "read":
    password = sys.stdin.buffer.read().decode()
    records = {}
    for item in db.search_users(0):
        name = item["account_name"]
        key = name.lower()
        if key in records or len(records) >= 10000:
            sys.exit(1)
        user = db.getsampwnam(name)
        if name != user.username:
            sys.exit(1)
        records[key] = describe(user)
        if name == target and password:
            credential = Credentials()
            credential.set_password(password)
            records[key]["matches"] = credential.get_nt_hash() == user.nt_passwd
    if target and target not in records:
        records[target] = {"state": "absent", "revision": baseline}
    print(json.dumps(records))
else:
    revision, password = sys.stdin.buffer.read().decode().split("\n", 1)
    if pwd.getpwnam(target).pw_uid != int(uid) or pwd.getpwuid(int(uid)).pw_name != target:
        sys.exit(1)
    if action == "sambaCreate":
        # create_user 拒绝同名覆盖，首次创建是停用状态，密码和启用标志一起写入。
        if revision != baseline:
            sys.exit(1)
        rid = db.create_user(target, samr.ACB_NORMAL)
        user = db.getsampwnam(target)
        if str(user.user_sid) != f"{domain}-{rid}" or user.username != target:
            sys.exit(1)
        user.plaintext_passwd = password
        user.acct_ctrl = samr.ACB_NORMAL
        db.update_sam_account(user)
        sys.exit(0)
    user = db.getsampwnam(target)
    if user.username != target or not revision or describe(user).get("revision") != revision:
        sys.exit(1)
    if action == "sambaDelete":
        db.delete_sam_account(user)
        sys.exit(0)
    if action == "sambaPassword":
        # smbpasswd 改密会重新启用停用账户，直接更新原记录以保留控制标志。
        user.plaintext_passwd = password
    elif action == "sambaDisable":
        user.acct_ctrl |= samr.ACB_DISABLED
    elif action == "sambaEnable" and user.nt_passwd:
        user.acct_ctrl &= ~samr.ACB_DISABLED
    else:
        sys.exit(1)
    db.update_sam_account(user)
