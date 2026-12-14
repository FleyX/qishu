#!/usr/bin/env bash
# 只在无网卡、独立内核的临时来宾中启用 NFS，容器仅安装测试依赖和运行 QEMU。
set -euo pipefail
tmp=$(mktemp -d)
container=
cleanup() {
  if [[ -n $container ]]; then docker rm -f "$container" >/dev/null; fi
  rm -rf "$tmp"
}
trap cleanup EXIT
CGO_ENABLED=0 GOARCH=amd64 GOOS=linux go build -o "$tmp/demo" ./tests/nfs
case ${1:-} in
  dual) extra="samba smbclient" ;;
  "") extra="" ;;
  *) exit 2 ;;
esac
container=$(docker run -d debian:13-slim sleep 1800)
docker cp "$tmp/demo" "$container:/demo"
if [[ -n $extra ]]; then docker cp tests/nfs/dual.sh "$container:/dual"; fi
docker exec -i -e EXTRA="$extra" "$container" bash -se <<'BUILD'
apt-get update
DEBIAN_FRONTEND=noninteractive apt-get install --no-install-recommends -y qemu-system-x86 linux-image-amd64 busybox-static cpio nfs-common nfs-kernel-server iproute2 e2fsprogs $EXTRA
set -e
k=$(ls /lib/modules)
mkdir -p /g/{dev,proc,sys,mnt,run,tmp,etc,bin,sbin,usr/bin,usr/sbin,lib/modules/$k,var/lib/nfs,lib64,srv}
cp -a /etc/{hosts,passwd,group,services,protocols,netconfig,nsswitch.conf,exports,nfs.conf} /g/etc/
mkdir -p /g/etc/exports.d
cp /bin/busybox /g/bin
ln -sf busybox /g/bin/sh
bins=""
if [[ -f /dual ]]; then
  cp /dual /g/
  bins="/usr/sbin/smbd /usr/bin/smbclient /usr/bin/testparm /usr/bin/smbcontrol /usr/bin/smbpasswd /usr/libexec/samba/*"
  mkdir -p /g/{etc/samba/qishu,var/lib/samba/private,var/cache/samba,var/log/samba,run/samba}
  cp -a --parents /usr/lib/x86_64-linux-gnu/samba /g/
fi
for bin in $bins /sbin/{rpc.nfsd,rpc.mountd,rpcbind,exportfs,mount.nfs,modprobe} /usr/sbin/ip /usr/bin/{mount,umount}; do
[ -f "$bin" ] || continue
cp -L --parents $bin /g/
ldd $bin | awk '$3 ~ /^\//{print $3}' | xargs -r cp -L --parents -t /g
done
cp -L /lib64/ld-linux-x86-64.so.2 /g/lib64
cp /lib/modules/$k/modules.* /g/lib/modules/$k/
for m in nfsd nfsv3 ext4 virtio_blk virtio_pci veth;do modprobe -S $k --show-depends $m|awk '/insmod/{print $2}' | xargs -r cp --parents -t /g;done
truncate -s 128M /disk
mkfs.ext4 -q -F /disk
cp /g/sbin/{exportfs,rpc.nfsd} /g/usr/sbin
cp /demo /g/demo
cat >/g/init <<'GUEST'
#!/bin/sh
/bin/busybox --install -s /bin
export PATH=/sbin:/usr/sbin:/usr/bin:/bin
mount -t proc proc /proc
mount -t sysfs sysfs /sys
mount -t devtmpfs dev /dev
set -e
for m in nfsd nfsv3 ext4 virtio_blk virtio_pci veth;do modprobe $m;done
mount /dev/vda /srv
/usr/sbin/ip link set lo up
mount -t nfsd nfsd /proc/fs/nfsd
touch /var/lib/nfs/etab
rpcbind
rpc.mountd -N 4
rpc.nfsd -N 4 4
cat /proc/fs/nfsd/threads
mkdir /srv/data
chmod 777 /srv/data
mkdir /srv/archive
echo "/srv/archive 198.51.100.128/26(ro,sync,root_squash,subtree_check,anonuid=1100,anongid=1200)" >/etc/exports
echo "# Qishu SHARE-001" >/etc/exports.d/qishu.exports
chmod 644 /etc/exports.d/qishu.exports
exportfs -ra
exportfs -s
/demo exportCreate
/demo exportUpdate
/demo exportDelete
/demo nfsRestore
exportfs -s
for i in 2 4 8 9; do
/usr/sbin/ip netns add c$i
/usr/sbin/ip link add s$i type veth peer name v$i netns c$i
/usr/sbin/ip addr add 198.51.100.$i/32 dev s$i
/usr/sbin/ip link set s$i up
/usr/sbin/ip route add 192.0.2.$i/32 dev s$i
/usr/sbin/ip netns exec c$i /usr/sbin/ip addr add 192.0.2.$i/32 dev v$i
/usr/sbin/ip netns exec c$i /usr/sbin/ip link set v$i up
/usr/sbin/ip netns exec c$i /usr/sbin/ip route add default dev v$i
/usr/sbin/ip netns exec c$i sh -ec '
i=$1
if mount.nfs -o vers=3,nolock,soft,timeo=10,retrans=1,retry=0 198.51.100.$i:/srv/data /mnt 2>/tmp/mount-error; then
  test "$i" != 8
  if test "$i" = 4; then
    test -f /mnt/from2
    if touch /mnt/from4 2>/tmp/write-error; then exit 1; fi
    grep -q "Read-only file system" /tmp/write-error
  else
    echo sample >/mnt/from$i
  fi
  umount /mnt
else
  test "$i" = 8
  grep -q "access denied" /tmp/mount-error
fi
' client "$i"
done
/demo exportDelete
test "$(stat -c %u:%g /srv/data/from2)" = 65534:65534
test "$(stat -c %u:%g /srv/data/from9)" = 0:0
test "$(cat /srv/data/from2)" = sample
test "$(cat /srv/data/from9)" = sample
test ! -e /srv/data/from4
test "$(exportfs -s |wc -l)" = 1
exportfs -s |grep '/srv/archive .*anonuid=1100,anongid=1200'
if [ -f /dual ]; then . /dual; fi
echo QISHU_NFS_OK
poweroff -f
GUEST
chmod +x /g/init
cd /g
find . | cpio --quiet -o -H newc >/init.cpio
BUILD
docker exec "$container" timeout 240 qemu-system-x86_64 -accel tcg -m 1024M -kernel /vmlinuz -initrd /init.cpio -append "console=ttyS0 panic=-1 quiet qishu_nfs_test=1" -drive file=/disk,format=raw,if=virtio,snapshot=on -nographic -no-reboot -nic none |tee "$tmp/console"
if [[ -n $extra ]]; then grep -q "^QISHU_DUAL_OK" "$tmp/console"; fi
grep -q '^QISHU_NFS_OK' "$tmp/console"
