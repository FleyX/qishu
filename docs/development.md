# 开发与验证

从仓库根目录运行。已验证环境为 Linux AMD64、Go 1.27.5、Node.js 26、pnpm 12、GNU Make。pnpm 依赖按 web/pnpm-lock.yaml 固定。无需 sudo、NAS 服务或全局安装前端工具。

| 命令 | 用途 |
|---|---|
| make setup | 下载 Go 模块并按锁文件安装前端依赖 |
| make api | 启动仅 API 的 Go 开发服务 |
| make dev | 另一个终端启动 Vite，访问 http://127.0.0.1:5173 |
| make fmt | 格式化 Go 与前端 |
| make lint | gofmt、go vet、ESLint、Prettier 和类型检查 |
| make test | Go 测试和 Vitest |
| make build | 构建 web/dist 再生成 bin/qishu |
| make check | 检查、测试与构建 |
| ./bin/qishu version | 输出开发版本 |
| ./bin/qishu serve | 启动内嵌前端与 API，Ctrl+C 退出 |

## 启动配置

默认普通账户运行 mock，不读取系统配置，也不使用私密目录。QISHU_MODE=native 时默认读取 /etc/qishu/config.json。可用 QISHU_CONFIG 显式指定文件，两个模式都检查指定的文件。最终模式为 native 时状态目录默认 /var/lib/qishu，可用 QISHU_DATA_DIR 指定，mock 也检查显式指定的目录。仅 native 模式探测 Helper，尚无系统采集。指定状态目录后启用[数据库持久化](database.md)。

配置文件为不超过 64 KiB 的 JSON 对象。mode 取 mock 或 native，listen 使用无区域标识的 IP 和非零端口。mock 默认 127.0.0.1:7380，仅限回环 HTTP，Vite 代理指向该地址。native 默认 [::]:7380，双栈系统接受 IPv4 和 IPv6。地址未就绪时从 250 ms 开始加倍退避，最多尝试 6 次，端口占用直接报错。文件校验通过后，非空 QISHU_MODE 和 QISHU_LISTEN 覆盖对应字段。未知键、重复键和无效值会阻止启动。请保留原件，另备有效文件后重新指定路径。

native 默认允许回环、IPv4 私网、IPv6 唯一本地和链路本地地址。可用 trustedNetworks 非空 CIDR 数组替换全部默认范围，如 `["127.0.0.1/32","192.0.2.0/24"]`。仅在反代终止 TLS 时设置 trustedProxies，如 `["127.0.0.1/32"]`，同时收窄 listen。见[代理约束](security.md#身份与传输)。

在普通账户下用新的临时目录验证 native 启动。访问 https://127.0.0.1:7380，通过本机 `openssl x509 -in "$base/state/https.pem" -noout -fingerprint -sha256` 核对浏览器证书指纹。

```sh
(
  set -e
  umask 077
  base=$(mktemp -d)
  mkdir "$base/state"
  printf '%s\n' '{"mode":"native","listen":"127.0.0.1:7380"}' > "$base/config.json"
  echo "$base"
  QISHU_CONFIG="$base/config.json" QISHU_DATA_DIR="$base/state" ./bin/qishu serve
)
```

使用规范绝对路径。配置文件须由 Web 账户持有，权限为 0400 或 0600。状态目录须由该账户持有、可读写和进入，权限为 0700 且无默认 ACL。遇到拒绝时核对属主、各级父目录和 ACL，见[启动边界](security.md#web-启动边界)。普通账户运行 go test ./internal/config，ACL 用例需 setfacl 和 getfacl。

## 双服务

仅在隔离 Debian 13 测试机操作。准备专用普通账户 qishu 和同名主组，按上节准备 /etc/qishu/config.json 与 /var/lib/qishu。确认 /run/qishu 未被占用，仅供 systemd 创建和清理。将 bin/qishu 安装为 root 持有的 /usr/local/bin/qishu（0755），将 [两个单元](../deploy/systemd/) 放入 /etc/systemd/system（root 持有，0644），执行 `systemctl daemon-reload`。

分别对 qishu-web 和 qishu-helper 使用 `systemctl start|status|stop|restart` 中的一项。两者无启动依赖。用 `ps -o user,group,args -p "$(systemctl show -p MainPID --value qishu-helper)"` 核对 root:qishu，换成 qishu-web 核对 qishu:qishu。检查 /run/qishu 为 root:qishu 0710，套接字见[诊断边界](security.md#helper-诊断)。

先起 Web，再起、停、重启 Helper，反序复测。通过 `journalctl -u qishu-web` 核对 available 首值和变化。Web 每 5 秒新建连接，失败时仅特权诊断不可用，/api/health 始终只反映 HTTP 存活。持续失败时核对两端身份、目录和 ACL。若路径冲突，先停 Helper，确认占用来源，保留未知文件。

## 验证路径

1. 启动开发双进程，确认 /api/health 经代理返回 ok。切换语言、主题和侧栏，刷新检查偏好。退出两个服务以释放端口。
2. make check 后执行 go test -tags embedded ./...。启动 bin/qishu serve，访问 http://127.0.0.1:7380，确认 HTML、Logo、JS 和 CSS 均可读取。/api/unknown 应返回 JSON 404。
3. 需要 ARM64 构建时，在生成 web/dist 后运行下列命令。交叉编译无法证明真实机器上的兼容性。

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags embedded -o bin/qishu-arm64 ./cmd/qishu
```

## 后续测试

解析器覆盖未知参数、损坏配置、冲突与回滚失败。验证只读角色不能触发变更或读取秘密。模拟正常、空、降级、任务失败及大规模资源。真实写入只在隔离 Debian 虚拟机进行，演练失败恢复及停用面板后业务连续性。按风险选择测试，不设全局覆盖率门槛。
