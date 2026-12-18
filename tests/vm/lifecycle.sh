#!/bin/bash
set -euo pipefail
[[ ${1:-} == isolated-kvm && $QISHU_VM =~ ^https://([0-9.]+):7380$ ]]
target=root@${BASH_REMATCH[1]}
# 一次性身份不落盘，不以命令行参数传递。
source_code=$(base64 -w0 tests/vm/lifecycle.py)
(cd web && node --input-type=module -e '
import * as age from "age-encryption";
const id=await age.generateX25519Identity();
const wrong=await age.generateX25519Identity();
process.stdout.write((await age.identityToRecipient(id))+"\n"+id+"\n"+wrong+"\n");
') | ssh -T -F /dev/null -oStrictHostKeyChecking=yes -oBatchMode=yes "$target" \
  "runuser -u qishu -- python3 -I -c \"import base64;exec(base64.b64decode('$source_code'))\""
