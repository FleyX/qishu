#!/bin/bash
# 只使用独占临时目录和新分配的回环设备，失败时不接管同名资源。
set -euo pipefail
export LC_ALL=C
[[ ${1:-} == isolated-kvm && $(systemd-detect-virt) == kvm && $EUID == 0 ]]
[[ $(df --output=avail -k /var/tmp | tail -1) -gt 3145728 ]]
base=$(mktemp -d /var/tmp/qvstore.XXXXXXXX)
pool=qv${base##*.}
vol=$pool/data
guid=
declare -A devices=()
mapping=
checkpoint() {
  if [[ ${mode:-} == panel ]]; then
    printf 'check %s %s\n' "$pool" "$1"
    read -rt 60 answer && [[ $answer == continue ]] || return 1
  fi
}
mode=${2:-}
cleanup() {
  set -e
  cd /
  if [[ -n $guid ]]; then
    [[ $(zpool list -Ho guid "$pool") == "$guid" ]] || return 1
    zpool destroy "$pool"
  fi
  if [[ -n $mapping ]]; then
    [[ $(dmsetup info -c --noheadings -o uuid "$pool" | xargs) == "$pool" ]] || return 1
    dmsetup remove "$pool"
  fi
  for f in "${!devices[@]}"; do
    loop=${devices[$f]}
    [[ $(losetup -nO BACK-FILE "$loop") == "$base/$f" ]] || return 1
    losetup -d "$loop"
  done
  rm -f "$base"/{a,b,c,check,stream,cut}
  if [[ -d $base/mnt ]]; then rmdir "$base/mnt"; fi
  rmdir "$base"
}
trap cleanup EXIT
for f in a b c; do fallocate -l 512M "$base/$f"; done
for f in a b c; do devices[$f]=$(losetup --find --show "$base/$f"); done
loop=${devices[a]}
sectors=$(blockdev --getsz "$loop")
dmsetup create "$pool" --uuid "$pool" --table "0 $sectors linear $loop 0"
mapping=yes
zpool create -o cachefile=none -O acltype=posixacl -m "$base/mnt" "$pool" mirror "/dev/mapper/$pool" "${devices[b]}"
guid=$(zpool list -Ho guid "$pool")
zfs create -o quota=64M "$vol"
cd "$base/mnt/data"
dd if=/dev/urandom of=sample bs=1M count=16 status=none
sha256sum sample > "$base/check"
zfs snapshot "$vol@base"
if dd if=/dev/urandom of=overflow bs=1M count=96 conv=fsync status=none 2>"$base/stream"; then exit 1; fi
grep -Eq 'Disk quota exceeded|No space left' "$base/stream"
rm overflow
sha256sum -c "$base/check"
zfs set quota=none "$vol"
for i in $(seq 1 1000); do zfs snapshot "$vol@series$i"; done
echo snapshots=$(zfs list -Ht snapshot -o name -r "$vol" | wc -l)
checkpoint snapshots
zpool sync "$pool"
dmsetup suspend --noflush "$pool"
dmsetup load "$pool" --table "0 $sectors error" || { dmsetup resume "$pool"; exit 1; }
dmsetup resume "$pool"
dd if=/dev/urandom of=delta bs=1M count=16 conv=fsync status=none
sha256sum delta >>"$base/check"
zpool sync "$pool"
zpool status -P "$pool" | grep -E 'state:|/dev/mapper/|/dev/dm-'
[[ $(zpool list -Ho health "$pool") == DEGRADED ]]
checkpoint degraded
sha256sum -c "$base/check"
zpool replace "$pool" "/dev/mapper/$pool" "${devices[c]}"
zpool wait -t resilver "$pool"
zpool scrub "$pool"
zpool wait -t scrub "$pool"
[[ $(zpool list -Ho health "$pool") == ONLINE ]]
zpool status "$pool" | grep 'with 0 errors'
sha256sum -c "$base/check"
zfs snapshot "$vol@after"
zfs send "$vol@after" >"$base/stream"
head -c 1048576 "$base/stream" >"$base/cut"
if zfs receive -s "$pool/partial" <"$base/cut" 2>/dev/null; then exit 1; fi
rm "$base/cut"
token=$(zfs get -Ho value receive_resume_token "$pool/partial")
[[ $token != - ]]
zfs send -t "$token" | zfs receive -s "$pool/partial"
cd "$base/mnt/partial"
sha256sum -c "$base/check"
cd /
zfs clone "$vol@after" "$pool/clone"
cmp "$base/mnt/clone/sample" "$base/mnt/data/sample"
echo changed >"$base/mnt/clone/sample"
if cmp -s "$base/mnt/clone/sample" "$base/mnt/data/sample"; then exit 1; fi
if zfs destroy "$vol@after" 2>/dev/null; then exit 1; fi
zfs destroy "$pool/clone"
echo changed > "$base/mnt/data/sample"
zfs rollback "$vol@after"
(cd "$base/mnt/data" && sha256sum -c "$base/check")
before=$(zpool list -Hpo size "$pool")
for key in b c; do
  fallocate -l 768M "$base/$key"
  losetup -c "${devices[$key]}"
  zpool online -e "$pool" "${devices[$key]}"
done
after=$(zpool list -Hpo size "$pool")
[[ $after -gt $before ]]
echo "capacity $before $after"
checkpoint expanded
(cd "$base/mnt/data" && sha256sum -c "$base/check")
# 密钥只经管道传给 ZFS，不修改既有密钥，也不写到来宾文件。
encrypted=$pool/locked
key=$(openssl rand -hex 32)
printf '%s\n' "$key" | zfs create -o encryption=on -o keyformat=passphrase -o keylocation=prompt "$encrypted"
cp "$base/mnt/data/sample" "$base/mnt/locked/sample"
zfs unmount "$encrypted"
zfs unload-key "$encrypted"
[[ $(zfs get -Ho value keystatus "$encrypted") == unavailable ]]
[[ ! -e $base/mnt/locked/sample ]]
if openssl rand -hex 32 | zfs load-key "$encrypted" 2>/dev/null; then exit 1; fi
[[ $(zfs get -Ho value keystatus "$encrypted") == unavailable ]]
printf '%s\n' "$key" | zfs load-key "$encrypted"
unset key
zfs mount "$encrypted"
cmp "$base/mnt/data/sample" "$base/mnt/locked/sample"
echo lock_unlock_ok
echo storage_ok
