# 仅供 run.sh 的独立来宾 PID 1 加载。
[ "$$" = 1 ] && grep -qw qishu_nfs_test=1 /proc/cmdline || exit 2
hostname guest
echo 'alice:x:1101:1102::/home/alice:/bin/false' >>/etc/passwd
echo 'stafftest:x:1102:' >>/etc/group
printf 'passwd: files\ngroup: files\nhosts: files\n' >/etc/nsswitch.conf
cat >/etc/samba/smb.conf <<'CONF'
[global]
server role = standalone server
map to guest = Bad User
load printers = no
disable spoolss = yes

# Qishu SHARE-001
[global]
include = /etc/samba/qishu/shares.conf
CONF
echo '# Qishu SHARE-001' >/etc/samba/qishu/shares.conf
secret=$(cat /proc/sys/kernel/random/uuid)
printf '%s\n%s\n' "$secret" "$secret" | smbpasswd -s -a alice
(umask 077; printf 'username = alice\npassword = %s\n' "$secret" >/run/auth)
unset secret
smbd -D
sleep 1
smbclient -g -L 127.0.0.1 -N -s /dev/null
smb() {
  /usr/sbin/ip netns exec c2 smbclient //198.51.100.2/books -A /run/auth -c "$1"
}
nfs() {
  /usr/sbin/ip netns exec c2 sh -ec '
    mount.nfs -o vers=3,nolock,soft,timeo=10,retrans=1,retry=0 198.51.100.2:/srv/data /mnt
    test "$(cat /mnt/smb)" = smb
    if [ "$1" = create ]; then echo nfs >/mnt/nfs; else echo after >/mnt/after-nfs; fi
    umount /mnt
  ' client "$1"
}
verify() {
  test "$(stat -c %i:%u:%g:%a /srv/data /srv/data/smb /srv/data/nfs)" = "$metadata"
  test "$(stat -c %u:%g:%a /srv/data)" = 0:0:777
  test "$(stat -c %u:%g /srv/data/smb)" = 1101:1102
  test "$(stat -c %u:%g /srv/data/nfs)" = 65534:65534
  test "$(cat /srv/data/smb)" = smb
  test "$(cat /srv/data/nfs)" = nfs
}
/demo shareCreate
/demo exportCreate
echo smb >/run/sample
smb 'put /run/sample smb'
nfs create
smb 'get nfs /run/read'
test "$(cat /run/read)" = nfs
metadata=$(stat -c %i:%u:%g:%a /srv/data /srv/data/smb /srv/data/nfs)
verify
/demo shareDelete
verify
nfs after
test "$(cat /srv/data/after-nfs)" = after
/demo exportDelete
verify
/demo exportCreate
/demo smbRestore
verify
/demo exportDelete
verify
smb 'get nfs /run/read2; put /run/sample after-smb'
test "$(cat /run/read2)" = nfs
test "$(cat /srv/data/after-smb)" = smb
verify
/demo shareDelete
verify
echo QISHU_DUAL_OK
