#!/bin/bash
# 用合成状态和瞬时计时器验证独立备份，避免注册正式计划或触发终端广播。
set -euo pipefail
[[ ${1:-} == isolated-kvm && $QISHU_VM =~ ^https://([0-9.]+):7380$ ]]
target=root@${BASH_REMATCH[1]}
backup_timer() {
  set -euo pipefail
  [[ $(systemd-detect-virt) == kvm && $EUID == 0 ]]
  read -r recipient
  read -r identity
  base=$(mktemp -d /var/tmp/qvbackup.XXXXXXXXXXXX)
  unit=qvbackup-${base##*.}
  started=no
  cleanup() {
    if [[ $started == yes ]]; then
      for suffix in timer service; do
        if systemctl is-failed --quiet "$unit.$suffix"; then
          systemctl reset-failed "$unit.$suffix" || return 1
        elif systemctl is-active --quiet "$unit.$suffix"; then
          systemctl stop "$unit.$suffix" || return 1
        fi
      done
    fi
    cd /
    runuser -u qishu -- find "$base/work" -xdev -mindepth 1 -delete
    rmdir "$base/work"
    rmdir "$base"
  }
  chmod 0711 "$base"
  install -d -o qishu -g qishu -m 0700 "$base/work"
  cd "$base/work"
  trap cleanup EXIT
  runuser -u qishu -- mkdir -m 0700 data archive
  port=$(python3 -I -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])')
  printf '{"listen":"127.0.0.1:%s"}' "$port" | runuser -u qishu -- bash -c "umask 077; cat >config.json"
  printf "%s" "$recipient" | runuser -u qishu -- bash -c "umask 077; cat >data/backup.pub"
  environment=(QISHU_MODE=native QISHU_CONFIG=$PWD/config.json QISHU_DATA_DIR=$PWD/data QISHU_BACKUP_DIR=$PWD/archive QISHU_BACKUP_KEEP=2)
  panel() { runuser -u qishu -- env -i PATH=/usr/bin:/bin "${environment[@]}" /usr/local/bin/qishu "$@"; }
  openssl rand -hex 24 | panel admin-init probe
  [[ ! -e data/https.pem ]]
  if panel backup-run 2>/dev/null; then exit 1; fi
  if compgen -G "archive/*.age" >/dev/null; then exit 1; fi
  echo missing_certificate_rejected
  # 首次启动一次隔离 Web 以创建 native 备份必需的证书，随后整个定时过程保持该副本停服。
  runuser -u qishu -- env -i PATH=/usr/bin:/bin "${environment[@]}" python3 -I - <<'PYTHON'
from pathlib import Path
import subprocess
import time
with subprocess.Popen(["/usr/local/bin/qishu", "serve"], stdout=subprocess.DEVNULL) as proc:
    try:
        for _ in range(100):
            if proc.poll() is not None:
                raise RuntimeError("副本启动失败")
            if Path("data/https.pem").is_file():
                break
            time.sleep(.1)
        else:
            raise TimeoutError()
    finally:
        proc.terminate()
        proc.wait(timeout=15)
PYTHON
  args=()
  for item in "${environment[@]}"; do args+=("--setenv=$item"); done
  systemd-run --quiet --unit="$unit" --on-active=3s --timer-property=AccuracySec=1s \
    --uid=qishu --gid=qishu -p UMask=0077 -p NoNewPrivileges=yes -p Type=oneshot -p RemainAfterExit=yes \
    "${args[@]}" /usr/local/bin/qishu backup-run
  started=yes
  for i in {1..30}; do
    if systemctl is-failed --quiet "$unit.service"; then exit 1; fi
    if [[ $(systemctl show "$unit.service" -p SubState --value) == exited ]]; then break; fi
    sleep 1
  done
  [[ $(systemctl show "$unit.service" -p SubState --value) == exited ]]
  [[ $(systemctl show "$unit.service" -p Result --value) == success ]]
  files=("$PWD"/archive/panel-*-core-*.age)
  [[ ${#files[@]} == 1 && -f ${files[0]} && ! -L ${files[0]} ]]
  [[ $(stat -c "%U %a" "${files[0]}") == "qishu 600" ]]
  printf "%s" "$identity" | panel restore "${files[0]}" >/dev/null
  panel db-check
  echo timer_restore_ok
}
script=$(declare -f backup_timer | base64 -w0)
(cd web && node --input-type=module -e '
import * as age from "age-encryption";
const id=await age.generateX25519Identity();
console.log(await age.identityToRecipient(id));
console.log(id);
') | ssh -T -F /dev/null -oStrictHostKeyChecking=yes -oBatchMode=yes "$target" \
  "bash -c \"\$(echo $script | base64 -d); backup_timer\""
