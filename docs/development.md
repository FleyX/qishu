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

默认普通账户运行 mock，不读取系统配置，也不使用私密目录。QISHU_MODE=native 时默认读取 /etc/qishu/config.json。可用 QISHU_CONFIG 显式指定文件，两个模式都检查指定的文件。最终模式为 native 时状态目录默认 /var/lib/qishu，可用 QISHU_DATA_DIR 指定，mock 也检查显式指定的目录。仅 native 模式探测 Helper 并读取系统摘要。指定状态目录后启用[数据库持久化](database.md)。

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

## 面板管理员与会话

使用与 Web 相同的普通账户、配置和状态目录。开发时先执行 README 的初始化步骤，再在同一环境运行 make api。未指定状态目录的 mock 只提供外壳与存活检查，账户接口返回 503。native 示例可在 serve 前沿用同样的两个环境变量执行 admin-init。

- 首次运行 `./bin/qishu admin-init owner`。账户名区分大小写，限 1 至 64 个英文字母、数字、点、下划线或连字符。已有任何账户即拒绝初始化。密码为 8 至 72 个 UTF-8 字节，终端隐藏输入，也可从受保护的标准输入读取一行。勿放入命令参数或日志。
- 忘记密码时先核对状态目录，以 Web 账户运行 `./bin/qishu admin-reset owner`。只允许重置已有且启用的面板管理员。遇到数据库占用时先停 Web，再检查数据库并重试。禁止删除原库重新初始化。
- 在配置 JSON 中可设 `"idleSeconds":7200`、`"lifetimeSeconds":604800`、`"failureLimit":5`，重启生效。前两项各允许 1 至 31536000 秒，空闲或总时长任一达到即失效。会话保存签发时的两项上限。Web 启动时收紧旧会话上限并清理过期记录，失败则停止启动。放宽策略只影响新会话。失败阈值允许 1 至 100。账户与来源 IP 分别计数，达到阈值后从 1 秒起逐次加倍，上限 64 秒。成功清除对应计数，一小时无失败或重启后清除内存计数。
- 用两个独立浏览器上下文登录，核对退出仅影响当前会话。刷新 /password，提交当前和新密码，核对两端均需重新登录。再次登录后执行本机重置，复查两端失效。检查登录、改密表单的 Tab、回车、语言与主题。
- 保持 Helper 离线。在 /accounts 创建只读用户，另开浏览器登录并刷新 /audit，核对无权限提示。在管理员窗口提升该用户，检查输错目标或本人密码被拒绝，确认成功后旧会话失效。复查禁用、删除和最后管理员保护，在 /audit 核对时间、主体、目标与结果。使用合成口令，确认页面、错误与日志中无凭据。

## 面板设置与恢复

CORE-011、AUTH-003、AUTH-005 使用上面的临时 native 示例。管理员打开 /settings，可调失败阈值、两项会话时限和 historyLimit（1 至 100，默认 20）。同步刷新保留页面内草稿，离开页面或浏览器重载会丢弃。页面也可调整[访问配置](#访问配置待确认)。文件读取或访问路径核对失败时显示运行值并禁写。SSH 编辑不会自动生效。保存后立即收紧旧会话，放宽只影响新会话，已有失败计数按新阈值计算。

- 配置文件须为 Web 账户持有的 0600 普通文件，无扩展属性。原子替换还需要可读写、可进入且无默认 ACL 的专用父目录，推荐 Web 账户持有、0700。部署时可用 /etc/qishu/panel/config.json 并为 Web 和本机 CLI 同设 QISHU_CONFIG。不要把含其他特权配置的目录交给 Web，不要移除现有 ACL。0400、旧只读卷、缺少配置文件或权限不足时只能查看。Docker 新配置卷使用 Web 专属目录，旧卷不改权。
- 在副本上修改 failureLimit，保留页面草稿后提交，应看到基线、最新值和草稿。再次修改文件后覆盖应再次冲突。恢复预览后若配置或历史变化，须重新选择版本核对策略，已删除版本不可恢复。检查重新载入、恢复预览、版本号、当前密码和审计。用只读用户刷新 /settings 验证拒绝；切换中英文、深浅主题，用 Tab、空格、回车完成操作。
- 状态目录中的 settings-history.json 保存替换前的策略和访问字段，旧版记录缺少访问字段时只恢复策略，最新在前。每次成功应用按新数量裁剪。settings.pending 是写前原件，含敏感配置。若写入中断留下该文件或无法确认其不存在，serve 在打开数据库和应用策略前停止，仍可用 doctor 和 db-check 诊断。遇到未决备份或历史异常，立即停 Web，私密另存完整配置、状态目录及临时文件。在副本上运行 db-check，核对审计、配置、备份和历史。若策略已成功提交而历史更新失败，以 settingsHistory 失败记录定位，不能假定策略已撤回。仅在确认访问字段、权限和有效版本后，于隔离副本恢复一致的配置与历史，另存移出未决备份，试启并验证登录再切换。无法核实则保留现场，不直接删除标记或覆盖原件。

## 访问配置待确认

CORE-011、AUTH-004、AUTH-005。仅在隔离环境操作。保留本机终端和配置副本，确保原端口可重新绑定。使用可写配置并取消 QISHU_LISTEN 后，在 /settings 修改监听 IP 与端口、可信客户端或可信代理 CIDR。列表用逗号分隔，清空恢复默认。mock 仅支持回环 HTTP。native 在直连自签名 HTTPS 与[可信代理终止 HTTPS](security.md#身份与传输)之间切换，不提供明文直连。切换前核对证书指纹、代理转发目标和网络隔离，换址不会自动重签证书。

1. 逐次输入待启用的监听地址和当前密码，勾选影响确认。历史恢复输入版本号和当前密码。切换会中断原有连接，即使端口不变也要重连。候选绑定失败立即尝试恢复。仅访问字段临时生效，同时提交的策略和历史等待确认。
2. 在新路径打开 /settings，必要时重新登录。代理切回通配直连时使用主机实际 IP，其他通配监听链接沿用当前主机名，反代链接沿用当前外部地址。面板无法推断代理或端口映射后的新公网地址，变化时使用实际 HTTPS 入口。核对候选值和倒计时，在 120 秒内点击确认。任何面板管理员均可确认。刷新从服务器取剩余时间，重复确认、旧连接、过期或外部编辑冲突均不能保留变更。
3. 放任倒计时结束，在原路径重新登录并检查 rollbackAccess 审计。超时会重建原监听，正常停服时直接丢弃候选。未确认候选只在内存中，异常重启按磁盘配置启动，未结束的测试审计不能证明已保存。临时切换和超时回退都通过新 TCP 连接请求本实例健康接口，直连 HTTPS 核验证书。原策略限制本机或使用反代时核对直接访问被拒绝，外部代理、证书域名及防火墙仍须从客户端验证。

运行 `QISHU_TEST_ACCESS_TIMEOUT=1 go test -race -count=1 ./internal/app -run TestAccessTimeout` 可在回环 HTTPS 上实测 120 秒超时、事件流关闭和恢复后重新订阅。

回退失败会停止 Web，保留原文件、审计和服务日志。先停服并私密另存配置、状态目录和故障证据，排查端口占用、地址、证书及权限。沿用 Web 普通账户和环境，取消 QISHU_LISTEN，运行 `qishu db-check`。配置与历史完整、无 settings.pending 时可运行 `qishu access-repair 7380`，端口改为本机可用端口。命令与 Web 通过状态目录 web.lock 互斥，试绑定后保存到 127.0.0.1，清除代理，native 仅允许 127.0.0.1/32 并使用 HTTPS。按现有策略保存历史并记录 repairAccess。重新启动，核对指纹并从本机登录。配置损坏、未决写入或历史异常按上节在副本核对，命令不会强制覆盖。

## 双服务

[手动部署](deployment.md)使用独立配置子目录与 Web 单元覆盖文件，避免 Web 获得任务目录写权限。

仅在隔离 Debian 13 测试机操作。准备专用普通账户 qishu 和同名主组，按上节准备 /etc/qishu/config.json 与 /var/lib/qishu。确认 /run/qishu 未被占用，仅供 systemd 创建和清理。将 bin/qishu 安装为 root 持有的 /usr/local/bin/qishu（0755），将 [两个单元](../deploy/systemd/) 放入 /etc/systemd/system（root 持有，0644），执行 `systemctl daemon-reload`。

分别对 qishu-web 和 qishu-helper 使用 `systemctl start|status|stop|restart` 中的一项。两者无启动依赖。用 `ps -o user,group,args -p "$(systemctl show -p MainPID --value qishu-helper)"` 核对 root:qishu，换成 qishu-web 核对 qishu:qishu。检查 /run/qishu 为 root:qishu 0710，套接字见[诊断边界](security.md#helper-诊断)。

先起 Web，再起、停、重启 Helper，反序复测。通过 `journalctl -u qishu-web` 核对 available 首值和变化。Web 每 5 秒新建连接，失败时仅特权诊断不可用，/api/health 始终只反映 HTTP 存活。持续失败时核对两端身份、目录和 ACL。若路径冲突，先停 Helper，确认占用来源，保留未知文件。

## Docker 隔离测试

CORE-004、CORE-008 使用本机 Linux Docker Engine 28+、Compose v2 或更新版、Bash、curl、OpenSSL 和上述构建工具。仅在隔离开发机使用合成数据。不要连接远程 Docker 或生产 NAS。每个工作区按绝对路径生成独立项目名，同一目录串行操作，移动目录前先清理。

| 命令 | 行为 |
|---|---|
| make docker-up | 安装项目依赖、构建内嵌二进制和 Debian 13 镜像，启动后打印项目名及随机回环网址 |
| make docker-smoke | 构建启动并从宿主回环读取健康接口和页面，检查权限及真实诊断，保留环境供浏览器复查 |
| make docker-rebuild | 重新构建并拆除旧容器和网络后启动，复用配置和状态卷，适合同目录切换版本后重测 |
| make docker-validate | 独立随机项目完成冒烟及集成验收，含真实 120 秒超时，成功自动清理 |
| make docker-clean | 删除本项目容器、网络、卷和测试镜像，卷内数据不可恢复。保留基础镜像和构建缓存 |

容器根文件系统只读，移除全部 Linux capabilities。Helper 以 root:qishu 运行，无网络。Web 以 qishu:qishu 运行 native，只读挂载共享运行卷，独占配置和状态卷。空卷从镜像初始化，已有内容不会重置。独立低权限转发进程共享 Web 网络命名空间，将测试端口的 TCP 流量送到容器回环 7380。宿主只发布到 127.0.0.1，禁止将其他容器接入测试网络。转发进程透传 TLS，Web 看到的是回环来源，此路径不验证真实客户端来源或可信代理。

脚本通过本机 Docker 从 Web 容器提取公开证书，用 curl --cacert 校验 HTTPS 证书及回环 IP。不要复制含私钥的 https.pem。手工访问输出的 HTTPS 网址时，先核对浏览器展示的 SHA-256 证书指纹与命令输出一致，再检查桌面加载。指纹不符立即停止。

先执行 make docker-smoke，再保持 Web 运行执行 make docker-rebuild。重建前后核对数据库和证书文件的 inode、创建时间及证书指纹，允许数据库原地升级。重建前 Web 未运行时仅做启动后冒烟。两次冒烟均检查 qishu.db 和 https.pem 由 Web 独占、权限 0600，同组其他账户无法读取。

冒烟要求 Web 日志出现诊断成功，同时验证同组不同 UID 能连接却拿不到诊断结果。失败保留现场，使用 `docker compose -p <项目名> -f tests/docker/compose.yaml ps -a` 检查状态，按需用 `logs web helper` 替换 `ps -a` 在本机排查。若异常退出遗留套接字，先确认卷归属与占用，勿覆盖未知文件。需要全新环境时确认测试数据可丢弃后清理再启动。容器验证不替代隔离虚拟机上的 systemd 演练。

### 一次性集成验收

运行 `make docker-validate`，另需 Python 3.11+（sqlite3 支持 serialize 和 deserialize）以及 curlimages/curl:latest。脚本在独立项目生成随机口令，验证 Helper 离线与恢复、账户授权、登录撤销、重扫、进度及审计。停服保留卷，在合成库退回 v1 后用仅测试镜像内的故障二进制触发迁移回滚，再恢复配置并由正常二进制升级。预期出现未决备份、迁移失败和配置损坏错误。测试期间临时允许项目桥上的独立 curl 客户端直连候选监听，验证伪造转发头被拒。不要将其他容器接入。

失败保留现场。核对输出中带随机后缀的项目名、卷和镜像标签，确认测试数据可丢弃后执行 `docker compose --env-file /dev/null -p "$project" -f tests/docker/compose.yaml down -v` 和 `docker image rm "$project:local"`。常规 docker-clean 不处理随机项目。浏览器演练另用 docker-smoke，执行 `docker compose -p "$project" -f tests/docker/compose.yaml exec web qishu admin-init owner`，交互输入合成口令，按上文和[验收记录](validation.md)复核。

## 验证路径

1. 启动开发双进程，确认 /api/health 经代理返回 ok。在 5173 端口登录后退出，核对会话接口返回 401。代理须保留浏览器 Host 以便服务端核对 Origin。切换语言、主题和侧栏，刷新检查偏好。退出两个服务以释放端口。
2. make check 后执行 go test -tags embedded ./...。启动 bin/qishu serve，访问 http://127.0.0.1:7380，确认 HTML、Logo、JS 和 CSS 均可读取。/api/unknown 应返回 JSON 404。
3. 需要 ARM64 构建时，在生成 web/dist 后运行下列命令。交叉编译无法证明真实机器上的兼容性。

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags embedded -o bin/qishu-arm64 ./cmd/qishu
```

## 后续测试

解析器覆盖未知参数、损坏配置、冲突与回滚失败。验证只读角色不能触发变更或读取秘密。模拟正常、空、降级、任务失败及大规模资源。真实写入只在隔离 Debian 虚拟机进行，演练失败恢复及停用面板后业务连续性。按风险选择测试，不设全局覆盖率门槛。

## 环境扫描

CORE-008、CORE-009。以 Web 普通账户沿用启动环境运行 `./bin/qishu doctor`，逐项查看依赖路径、受影响能力和可读计数。默认 mock 仅演示，native 仅在隔离测试机验证。命令独立采集，不打开数据库。退出成功表示诊断完成，仍需核对各项状态。

登录后概览首次读取生成进程内快照。刷新只读取快照，按读取时刻判断是否已满五分钟。管理员打开 /diagnostics 重新扫描，在 /audit 核对结果。成功表示已发布快照，允许单项失败。扫描中并发读取可能返回 503，稍后刷新。Helper 状态为采样时的端点诊断，停启后重扫复核，不影响普通账户读取。只读用户看不到端点、工具路径和安装检查详情，不能重扫。

| 摘要 | 原生范围 | 固定工具 |
|---|---|---|
| ZFS | /proc/spl/kstat/zfs 下统计子目录 | /usr/sbin/zpool |
| SMB | /etc/samba/smb.conf 非 global 节数 | /usr/sbin/smbd |
| NFS | /etc/exports 中以绝对路径开头的导出行 | /usr/sbin/exportfs |
| systemd | /etc/systemd/system 直属普通 .timer 文件 | /usr/bin/systemctl |

仅检查工具文件及执行位，不执行程序。未安装表示固定位置缺失，仍可展示已读计数。可读项最多只读，可管理和部分可管理仅在模拟环境演示。无法确认时显示未知，不以零填补。主文件最多读取 8 MiB，不展开引用、解析续行或核验生效状态。统计不包含额外配置目录、发行版定时器和运行时任务。固定路径拒绝符号链接及跨挂载读取，不访问设备、池内容或共享目标，不安装、导入、接管或更改系统资源。配置和系统目录应位于常在线系统盘。

隔离测试中切换中英文与主题，用 Tab 和回车操作刷新、重扫。以只读用户刷新诊断页核对拒绝。运行 `go test ./internal/modules/environment` 验证合成目录与过期快照。容器内用 Web 身份执行 doctor，对照概览，停启 Helper 后分别重扫，核对普通项不变。

## 后台操作

CORE-005、CORE-006、AUTH-002、AUTH-003。管理员在 /diagnostics 提交重扫后，按返回的 ID 在 /operations 核对进度。0% 表示已受理，50% 表示资源采集结束，100% 表示完成发布。部分数据不可用时查看诊断项。切页、关闭浏览器或网络中断不会请求取消。取消只在发布前接受，显示正在取消，等采集退出才显示已取消。取消或失败保留原快照。会话失效后未获准发布的扫描需重新提交。

每个状态目录只允许一个 Web 进程持锁运行。Web 独占 web.lock（Web 账户持有的 0600 空普通文件），退出后保留文件并释放锁，运行期间禁止删除或替换。数据库打开时另锁目录，允许本机 CLI 在线重置管理员密码。

操作记录持久化，环境快照仍在内存。重启后先核对 SQLite 中的进度与结果，保留已完成记录。只读扫描无系统变更，仍在采集或取消且没有提交结果的记录标为已中断，证据矛盾的标为结果未知。不会重放操作。终态写入失败时检查状态目录、数据库和磁盘，停服保留现场并按[恢复说明](database.md)核对后重启。

在隔离环境打开两个窗口，以管理员和只读用户分别登录。用 Tab、回车提交重扫，刷新操作页，切换语言与主题。断开一个窗口的网络，在另一管理员窗口完成扫描，恢复网络后按 ID 对照结果。检查只读用户直接访问 /operations 被拒绝，退出、改密、重置、调整角色、禁用和删除后旧连接不再接收事件。缩短空闲时间，仅保持订阅，核对到期失效。用 go test -race ./internal/modules/auth ./internal/httpapi 验证合成扫描的取消竞争、恢复及事件鉴权。

## 实时概览

MON-001、MON-002、MON-003、MON-004、HOME-001 在概览页共用环境扫描与实时指标。健康摘要标注数据不完整、扫描异常及对应资源，容量展示内存、Swap 与各块设备的原始大小。环境扫描的 timer 数量不代表近期计划任务，后台操作也不计入。未接入计划任务时不生成相应入口。

Web 启动后采集首个样本，最近 15 分钟的样本保存在内存中，重启清空。可见页面按查看间隔请求，服务端合并间隔内的请求。无人查看时，距上次采样满空闲间隔后自动采集，恢复查看后按查看间隔更新。面板管理员在概览调整查看间隔（5 至 30 秒，默认 5 秒）和空闲间隔（60 至 600 秒，默认 60 秒）。策略随面板数据库持久化，与访问路径和会话时限独立。并发编辑冲突时取消草稿，核对最新值再编辑。

断线后自动重试，最后一次成功响应超过两个查看间隔时标记过期。图表不连跨越两个查看间隔的缺口，采集间隔超过当前采样周期两倍时重建 CPU 和设备速率基线。会话撤销或无权限时停止刷新。选中逻辑核心标题后按 Enter 或空格展开。mock 使用明确标记的合成序列，native 读取失败不回退到模拟值。

隔离验收时核对以下来源，使用同一时间段的增量比较 CPU。

- 主机、内核和运行秒数分别来自 /proc/sys/kernel/hostname、/proc/sys/kernel/osrelease 和 /proc/uptime 首列。
- /proc/stat 的 cpu 与各 cpuN 前八列增量合计为分母，扣除 idle 和 iowait 后计算使用率。首次、计数回退或无增量时留空。/proc/loadavg 取前三列。
- /proc/meminfo 的 MemTotal 减 MemAvailable 为已用，Cached 为缓存，SwapTotal 减 SwapFree 为已用 Swap。界面按 1024 KiB 换算为 MiB。
- MON-003 网络读取 /sys/class/net 下各接口的 statistics/rx_bytes 和 tx_bytes。排除 lo，汇总只计 iflink 等于 ifindex 且没有 lower_ 链接的接口，避免重复计算 VLAN、桥与绑定设备。其余接口可单独查看。
- 磁盘读取 /sys/block 下整盘 stat 第 3、7 列和 size，均按 512 字节扇区换算。排除 loop 和 ram，汇总只计 slaves 为空的设备。HOME-001 逐项列出容量，逻辑层与底层不相加。容量不代表文件系统可用空间。只读内核计数与容量，不打开块设备、不访问挂载点、不查询 SMART。
- MON-004 仅在 /sys/class/hwmon 下读取 coretemp 和 k10temp 的 temp1_input（毫摄氏度），打开目录后核对驱动名。达到有效 temp1_crit 时在健康摘要列出传感器。缺少临界值不推测告警阈值。临界值、零度、无数据、单项读取失败和断线过期分别核对。
- 磁盘仅读取 device/power/runtime_status 并复核 diskseq。suspended 只表示内核运行时电源挂起，不能据此判定盘片休眠。中英文界面均标明磁盘温度未知，并显示最近一次电源状态采样时间。active 不能证明盘片正在旋转，缺少接口或无法确认时显示未知。未接入可保证不唤醒的磁盘温度源，不读取 drivetemp、NVMe 温度或 SMART。物理盘休眠和温度待隔离设备核验。
- 使用 Tab 聚焦网络或磁盘选择框，方向键切换汇总和单设备。核对同一设备两次计数差除以实际间隔秒数。名称与 ifindex 或 diskseq 一起标识设备。首次、计数回退和设备重现时重新取基线。局部故障标注数据不完整，汇总仅包含可计算的底层速率。所选设备消失后保留离线提示，重新选择可查看其他设备。

## 应用导航与个人收藏

HOME-002 的独立页面为 `/navigation`。面板管理员设置公共名称、分组、组内顺序、描述、本地图标和至少一个内外网地址。分组按名称排列，组内按顺序值升序，同值按名称、编号排列。编辑分组可移动链接。删除前确认对全部收藏的影响，删除后无法从面板撤销。

所有面板账户均可收藏和取消收藏，概览仅展示本人收藏。默认内网，手动切换的访问模式在两个页面共用，缺少对应地址时不自动回退。重新进入或刷新可查看其他账户的变更，打开前重新读取记录。断线后可刷新重试。只填写可信的 HTTP 或 HTTPS 网页，地址对所有登录账户可见，禁止包含令牌、口令等秘密。面板不检测可达性、不加载远程图标、不判断目标网站可信度。
