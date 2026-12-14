#!/usr/bin/env bash
# 仅在独立内核和一次性文件型虚拟设备中创建池和共享。容器不映射宿主设备，不加载内核模块。
set -euo pipefail
tmp=$(mktemp -d)
container=
cleanup(){
  if [[ -n $container ]]; then docker rm -f "$container" >/dev/null; fi
  rm -rf "$tmp"
}
trap cleanup EXIT
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -o "$tmp/demo" ./tests/shadow
container=$(docker run -d debian:13-slim sleep 3600)
docker cp "$tmp/demo" "$container:/demo"
docker exec -i "$container" bash -se <<'BUILD'
sed -i 's/^Components: main$/Components: main contrib/' /etc/apt/sources.list.d/debian.sources
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends busybox-static cpio qemu-system-x86 linux-image-amd64 linux-headers-amd64 iproute2 dkms samba samba-vfs-modules smbclient
echo parallel_jobs=3 >>/etc/dkms/framework.conf
apt-get install -y --no-install-recommends zfs-dkms zfsutils-linux
useradd -M alice
useradd -M eve
k=$(ls /lib/modules)
mkdir -p /g/{dev,proc,sys,run,tmp,etc/samba,bin,sbin,usr/bin,usr/sbin,lib/modules/$k,lib64,srv,var/lib/samba/private,var/cache/samba,var/log/samba}
cp -a /etc/{passwd,group,shadow,services,protocols,nsswitch.conf} /g/etc/
echo '127.0.0.1 localhost guest' >/g/etc/hosts
ln -s /proc/mounts /g/etc/mtab
ln -s /run /g/var/run
ln -s /run/lock /g/var/lock
cp /bin/busybox /g/bin
ln -s busybox /g/bin/sh
cp -a --parents /usr/lib/x86_64-linux-gnu/{samba,gconv} /usr/share/samba /usr/libexec/samba /g/
for bin in /usr/sbin/{smbd,zfs,zpool,mount.zfs,modprobe,ip} /usr/bin/{env,mount,umount,smbclient,smbcontrol,smbpasswd,testparm} /usr/libexec/samba/{rpcd_classic,samba-dcerpcd}; do
  cp -L --parents "$bin" /g/
  ldd "$bin"|awk '$3 ~ /^\//{print $3}'|xargs -r cp -L --parents -t /g
done
cp /g/usr/sbin/{modprobe,mount.zfs} /g/sbin/
cp /g/usr/bin/mount /g/bin/
cp -L /lib64/ld-linux-x86-64.so.2 /g/lib64
cp /lib/modules/$k/modules.* /g/lib/modules/$k/
modprobe -S "$k" --show-depends zfs|awk '/insmod/{print $2}'|xargs -r cp --parents -t /g

cp /demo /g/demo
cat >/g/init <<'GUEST'
#!/bin/sh
/bin/busybox --install -s /bin
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
mount -t proc proc /proc
mount -t sysfs sysfs /sys
mount -t devtmpfs dev /dev
trap 'poweroff -f' EXIT
set -e
hostname guest
mkdir -p /run/lock /run/samba /dev/shm
chmod 1777 /tmp
ip link set lo up
modprobe zfs
truncate -s 256M /vdev
zpool create -o cachefile=none -O acltype=posixacl -m /srv/data tank /vdev
chmod 777 /srv/data
mkdir /srv/archive
cat >/etc/samba/smb.conf <<'SMB'
[global]
interfaces = lo
bind interfaces only = yes
map to guest = Bad User
[archive]
path = /srv/archive
valid users = alice

# Qishu SHARE-001
[global]
include = /etc/samba/qishu/shares.conf
SMB
mkdir /etc/samba/qishu
echo "# Qishu SHARE-001" >/etc/samba/qishu/shares.conf
for u in alice eve; do
  p=$(head -c 18 /dev/urandom |base64)
  printf '%s\n%s\n' "$p" "$p" | smbpasswd -a -s "$u"
  printf 'username=%s\npassword=%s\n' "$u" "$p" > /run/$u
  chmod 600 /run/$u
done
smbd -D
sleep 1
smbcontrol smbd ping
smbclient -g -L 127.0.0.1 -N -s /dev/null -t 10
export QISHU_GUEST=shadow
QISHU_EXPECT=empty /demo -test.v
zfs snapshot tank@manual
QISHU_EXPECT=naming /demo -test.v
echo old >/srv/data/sample
echo private >/srv/data/restricted
chmod 600 /srv/data/restricted
zfs snapshot tank@auto-0123456789abcdef-20261201-235959
echo current >/srv/data/sample
chmod 644 /srv/data/restricted
/demo -test.v
client(){
  smbclient //127.0.0.1/books -A /run/"$1" -c "$2"
}
version=@GMT-2026.12.01-23.59.59
client alice 'allinfo sample' | grep -Fx "$version"
client alice "get $version/sample /run/copy"
test "$(cat /run/copy)" = old
client alice 'put /run/copy restored'
cmp /run/copy /srv/data/restored
test "$(cat /srv/data/sample)" = current
client alice "get $version/restricted /run/restricted" | grep NT_STATUS_ACCESS_DENIED
test ! -s /run/restricted
client eve "get $version/sample /run/denied" | grep NT_STATUS_ACCESS_DENIED
test ! -e /run/denied
test "$(zfs list -H -t snapshot -o name |wc -l)" = 2
echo QISHU_SHADOW_OK
GUEST
chmod +x /g/init
cd /g
find . | cpio --quiet -o -H newc >/init.cpio
BUILD
docker exec "$container" timeout 180 qemu-system-x86_64 -accel tcg -cpu max -m 1536M -kernel /vmlinuz -initrd /init.cpio -append 'console=ttyS0 panic=-1 quiet qishu_shadow_test=1' -nographic -no-reboot -nic none | tee "$tmp/console"
grep -q '^QISHU_SHADOW_OK' "$tmp/console"
