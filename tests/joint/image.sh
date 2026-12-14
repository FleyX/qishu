#!/bin/bash
set -euo pipefail
# 仅由 run.sh 在本次容器内运行，避免复制容器运行时的挂载和凭据。
test -e /.dockerenv
mkdir -p /g/{proc,sys,dev,run,tmp,root,home,srv,mnt,opt,media,var/{lib,log,cache}}
cp -a /{bin,lib,lib64,sbin,etc,usr} /g/
cp -a /var/lib/{nfs,samba} /g/var/lib/
mkdir -p /g/var/{cache,log}/samba
ln -s /run /g/var/run
ln -s /run/lock /g/var/lock
chmod 1777 /g/tmp
echo guest >/g/etc/hostname
echo '127.0.0.1 localhost guest' >/g/etc/hosts
: >/g/etc/resolv.conf
: >/g/etc/machine-id
cat >/g/etc/systemd/system/joint.service <<'UNIT'
[Unit]
After=dbus.service local-fs.target
Wants=dbus.service
[Service]
Type=oneshot
StandardOutput=tty
StandardError=tty
TTYPath=/dev/ttyS0
ExecStart=/bin/bash /launch
ExecStopPost=/sbin/poweroff -f
TimeoutStartSec=1800
[Install]
WantedBy=multi-user.target
UNIT
cat >/g/launch <<'INIT'
set -eu
grep -qw qishu_joint=1 /proc/cmdline
tar xf /dev/vdb -C /root
cd /root
bash guest.sh
INIT
systemctl --root=/g enable joint
systemctl --root=/g disable nfs-server smbd nmbd
truncate -s 4G /disk
mkfs.ext4 -F -q -d /g /disk
