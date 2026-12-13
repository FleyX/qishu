#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
project=qishu-test-$(pwd -P | sha256sum | cut -c1-16)
if [[ ${1:-} == validate ]]; then project+=-$(openssl rand -hex 8); fi
image=$project:local
compose=(docker compose --env-file /dev/null -p "$project" -f tests/docker/compose.yaml)
unset COMPOSE_REMOVE_ORPHANS
[[ $(docker context inspect --format '{{.Endpoints.docker.Host}}') == unix://* ]] || {
    echo '仅允许本机 Docker Unix Socket' >&2
    exit 1
}

# Compose 会复用同名卷。拒绝接管非本项目卷，包括带挂载参数的卷。
volumes=$(docker volume ls -q)
for key in config state runtime; do
    volume=${project}_$key
    if grep -Fxq "$volume" <<<"$volumes"; then
        owner=$(docker volume inspect -f '{{index .Labels "com.docker.compose.project"}} {{index .Labels "com.docker.compose.volume"}} {{.Driver}} {{len .Options}}' "$volume")
        [[ $owner == "$project $key local 0" ]] || { echo "卷冲突 $volume" >&2; exit 1; }
    fi
done

if docker image inspect "$image" >/dev/null 2>&1; then
    [[ $(docker image inspect -f '{{index .Config.Labels "qishu.test"}}' "$image") == "$project" ]] || { echo "镜像冲突 $image" >&2; exit 1; }
fi

case ${1:-} in
    clean)
        "${compose[@]}" down -v
        if docker image inspect "$image" >/dev/null 2>&1; then
            docker image rm "$image"
        fi
        exit ;;
    up|rebuild|smoke|validate) ;;
    *) exit 2 ;;
esac

make setup
make build
context=$(mktemp -d)
trap 'rm -rf "$context"' EXIT
cp bin/qishu tests/docker/Dockerfile "$context/"
CGO_ENABLED=0 go build -trimpath -o "$context/fixture" ./tests/docker
if [[ $1 == validate ]]; then
    # 仅在一次性镜像注入先写后失败的迁移，验证原库逐字节恢复。
    CGO_ENABLED=0 go build -trimpath -ldflags "-X 'qishu/internal/database.indexes=DELETE FROM accounts; SELECT * FROM absent;'" -o "$context/fault" ./cmd/qishu
    echo 'COPY fault /usr/local/bin/' >>"$context/Dockerfile"
fi
docker build --builder default --network none --label "qishu.test=$project" -t "$image" "$context"
web=("${compose[@]}" exec -T web)
# 数据库升级可能改变内容，核对文件身份和创建时间，允许原地迁移。
state_identity() {
    "${web[@]}" stat -c '%i %w' /var/lib/qishu/qishu.db /var/lib/qishu/https.pem || return 1
    "${web[@]}" fixture cert | openssl x509 -noout -fingerprint -sha256
}
previous=
if [[ $1 == rebuild ]]; then
    running=$("${compose[@]}" ps -q --status running web)
    if [[ -n $running ]]; then
        previous=$(state_identity) || exit 1
    fi
    "${compose[@]}" down
fi
"${compose[@]}" up -d --force-recreate
address=$("${compose[@]}" port web 17380)
[[ $address =~ ^127\.0\.0\.1:[0-9]+$ ]]
url=https://$address
cert=$context/web.crt
get() { curl -q --cacert "$cert" --noproxy '*' -fsS --max-time 3 "$url$1"; }
for attempt in {1..20}; do
    if "${web[@]}" fixture cert >"$cert" 2>/dev/null && get /api/health >/dev/null 2>&1; then break; fi
    sleep 1
done
[[ $(get /api/health) == '{"data":{"status":"ok"}}' ]]
echo "$project $url"
openssl x509 -in "$cert" -noout -fingerprint -sha256
if [[ -n $previous ]]; then
    current=$(state_identity)
    [[ $previous == "$current" ]] || { echo '重建后数据库或证书身份变化' >&2; exit 1; }
    echo '重建保留数据库与证书'
fi
[[ $1 != up ]] || exit 0

get / | grep -F 'id="app"'
# Web 与 Helper 独立启动，等待首次成功探测后再检查套接字。
for attempt in {1..10}; do
    if "${compose[@]}" logs web | grep -F 'helper diagnostic available=true'; then
        break
    fi
    [[ $attempt != 10 ]] || { echo '等待 Helper 诊断超时' >&2; exit 1; }
    sleep 1
done
"${web[@]}" sh -ec '
    test "$(id -u)" = 17000
    test "$(stat -c %u:%g:%a /etc/qishu/config.json)" = 17000:17000:600
    test "$(stat -c %u:%g:%a /var/lib/qishu)" = 17000:17000:700
    for file in /var/lib/qishu/qishu.db /var/lib/qishu/https.pem; do
        test -s "$file"
        test "$(stat -c %u:%g:%a:%h "$file")" = 17000:17000:600:1
    done
    test "$(stat -c %u:%g:%a /run/qishu)" = 0:17000:710
    test "$(stat -c %u:%g:%a /run/qishu/helper.sock)" = 0:17000:660
    fixture probe
'
"${compose[@]}" exec -T -u nobody:qishu web sh -ec '
    test ! -r /etc/qishu/config.json
    test ! -w /etc/qishu
    test ! -x /var/lib/qishu
    test ! -r /var/lib/qishu/qishu.db
    test ! -r /var/lib/qishu/https.pem
    fixture probe
'
echo '冒烟测试通过'

if [[ $1 == validate ]]; then
    python3 tests/docker/validate.py "$project" "$url" "$cert"
    "${compose[@]}" down -v
    docker image rm "$image"
fi
