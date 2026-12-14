#!/bin/bash
set -euo pipefail
grep -qw qishu_joint=1 /proc/cmdline
test "$(systemd-detect-virt)" = qemu
echo JOINT_BOOT
useradd --system --user-group --no-create-home --shell /usr/sbin/nologin qishu
install -d -o qishu -g qishu -m 0700 /etc/qishu/panel /var/lib/qishu
runuser -u qishu -- sh -c 'umask 077; echo "{}" >/etc/qishu/panel/config.json'
install -m 0755 qishu /usr/local/bin/qishu
install -m 0644 qishu-{helper,web}.service /etc/systemd/system/
mkdir /etc/systemd/system/qishu-web.service.d
printf '[Service]\nEnvironment=QISHU_CONFIG=/etc/qishu/panel/config.json\n' > /etc/systemd/system/qishu-web.service.d/panel.conf
systemctl daemon-reload
umask 077
cat /proc/sys/kernel/random/uuid >/run/password
runuser -u qishu -- env QISHU_MODE=native QISHU_CONFIG=/etc/qishu/panel/config.json /usr/local/bin/qishu admin-init owner </run/password
umask 022
systemctl enable --now qishu-helper qishu-web
cat >/etc/samba/smb.conf <<'CONF'
[global]
server role = standalone server
CONF
pdbedit -L >/dev/null
systemctl start smbd nfs-server
ip netns add client
ip link add server type veth peer name peer netns client
ip addr add 192.0.2.1/24 dev server
ip link set server up
ip -n client addr add 192.0.2.2/24 dev peer
ip -n client link set peer up
mkdir /srv/data
chmod 0777 /srv/data
smbcontrol smbd ping
smbclient -g -L 127.0.0.1 -N -s /dev/null
python3 -c "from samba.samba3 import param,passdb"
python3 -u joint.py
