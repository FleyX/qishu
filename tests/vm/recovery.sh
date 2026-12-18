#!/bin/bash
# 在来宾普通账户的私有临时目录内运行合成数据恢复测试，绝不复用部署配置。
set -euo pipefail
[[ ${1:-} == isolated-kvm && $QISHU_VM =~ ^https://([0-9.]+):7380$ ]]
target=root@${BASH_REMATCH[1]}
tmp=$(mktemp -d)
trap 'rm -f "$tmp"/{app,database,backup,auth,remotes,disks,zfs}.test; rmdir "$tmp"' EXIT
for pkg in app database modules/{backup,auth,remotes,disks,zfs}; do
  CGO_ENABLED=0 go test -c -o "$tmp/${pkg##*/}.test" "./internal/$pkg"
done
tar -C "$tmp" -cf - app.test database.test backup.test auth.test remotes.test disks.test zfs.test |
ssh -T -F /dev/null -oStrictHostKeyChecking=yes -oBatchMode=yes "$target" '
  test "$(systemd-detect-virt)" = kvm && exec runuser -u qishu -- env -i PATH=/usr/bin:/bin QISHU_TEST_ACCESS_TIMEOUT=1 bash -c '\''
    set -eu
    cd "$(mktemp -d)"
    trap "rm -f app.test database.test backup.test auth.test remotes.test disks.test zfs.test; rmdir -- \"$PWD\"" EXIT
    tar -xf -
    ./auth.test -test.v -test.run="^Test(Channel.*|MessageChannels|MessageReceiptDeadline|Notification.*|Alert.*|ServiceAlerts|SmartAlertEvidence|ConfirmedStopAlerts)$"
    ./disks.test -test.v -test.run="^TestSMART"
    ./zfs.test -test.v -test.run="^Test(AvoidDatasetWake|RestoreWakeKeepsTopologyChecks)$"
    QISHU_TEST_RCLONE=/usr/bin/rclone ./remotes.test -test.v
    for exe in database backup app; do ./$exe.test -test.v -test.timeout=5m; done
  '\'''
