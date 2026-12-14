#!/usr/bin/env bash
# 只向新建的容器复制构建物、两个发布单元和测试脚本。全部系统操作在离线来宾里完成。
set -euo pipefail
test -x bin/qishu
tmp=$(mktemp -d)
c=
cleanup(){
  if [[ -n $c ]]; then docker rm -f "$c" >/dev/null; fi
  rm -rf "$tmp"
}
trap cleanup EXIT
c=$(docker run -d debian:13-slim sleep 3600)
docker exec -i "$c" bash -se <<'BUILD'
sed -i 's/^Components: main$/Components: main contrib/' /etc/apt/sources.list.d/debian.sources
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends qemu-system-x86 linux-image-amd64 linux-headers-amd64 busybox-static cpio nfs-common nfs-kernel-server iproute2 e2fsprogs samba smbclient python3-samba acl systemd-sysv dbus dkms
echo parallel_jobs=4 >>/etc/dkms/framework.conf
apt-get install -y --no-install-recommends zfs-dkms zfsutils-linux
BUILD
docker exec -i "$c" bash -s <tests/joint/image.sh
tar cf - -C bin qishu -C ../deploy/systemd qishu-web.service qishu-helper.service -C ../../tests/joint guest.sh joint.py |docker exec -i "$c" sh -c 'cat >/payload'
docker exec "$c" timeout 1500 qemu-system-x86_64 -accel tcg -cpu max -m 2048 -smp 2 \
  -kernel /vmlinuz -initrd /initrd.img -append "console=ttyS0 root=/dev/vda rw panic=-1 quiet qishu_joint=1 systemd.mask=serial-getty@ttyS0.service" \
  -drive file=/disk,format=raw,if=virtio,snapshot=on \
  -drive file=/payload,if=virtio,readonly=on,format=raw -nographic -no-reboot -nic none | tee "$tmp/console"
grep -q '^QISHU_JOINT_OK' "$tmp/console"
