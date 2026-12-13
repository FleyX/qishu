# 开发与验证

从仓库根目录运行。已验证环境为 Linux AMD64、Go 1.27.5、Node.js 26、pnpm 12、GNU Make。pnpm 依赖按 web/pnpm-lock.yaml 固定。无需 sudo、NAS 服务或全局安装前端工具。

| 命令 | 用途 |
|---|---|
| make setup | 下载 Go 模块并按锁文件安装前端依赖 |
| make api | 启动仅 API 的 Go 开发服务 |
| make dev | 另一个终端启动 Vite，访问 http://127.0.0.1:5173 |
| make fmt | 格式化 Go 与前端 |
| make lint | gofmt、go vet、ESLint、Prettier 和类型检查 |
| make test | Go 测试、Vitest 和[监控基准合成测试](monitor-validation.md)（需 Python 3.11+） |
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

先起 Web，再起、停、重启 Helper，反序复测。通过 `journalctl -u qishu-web` 核对 available 首值和变化。Web 每 5 秒新建连接，失败时诊断、计划任务编辑与执行日志不可用，执行历史仅保留已保存的摘要，/api/health 始终只反映 HTTP 存活。持续失败时核对两端身份、目录和 ACL。若路径冲突，先停 Helper，确认占用来源，保留未知文件。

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

MON-001、MON-002、MON-003、MON-004、HOME-001 在概览页共用环境扫描与实时指标。健康摘要标注数据不完整、扫描异常及对应资源，容量展示内存、Swap 与各块设备的原始大小。环境扫描的 timer 数量不代表近期计划任务，后台操作也不计入。[近期任务](#计划任务清单)独立读取，监控失败仍可进入清单。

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

## 历史监控

MON-005、MON-006 默认启用历史，保留 365 天。面板管理员在概览的采样策略中设置 1 至 365 天或停用记录。缩短期限会在下一次批处理清理过期样本，延长无法找回已清理的记录。停用会丢弃未落盘批次，已有记录按原规则降采样和到期清理。实时采样继续，重新启用从下一个新样本开始。

默认显示实时 15 分钟。时间范围可切换到已落盘的最近 15 分钟、1 小时、24 小时、7 天、30 天、1 年（365 天）或本地起止时间。历史每分钟刷新。主机、健康、容量与温度摘要仍显示实时数据。CPU 总使用率、内存使用率、负载、网络和磁盘速率共用时间轴。悬停定位最近一次实际采样，或用 Tab 聚焦图表后按左右键逐点查看。缺测值显示未知，跨度超过两倍粒度的点不连线。单设备列表来自所选区间。

每分钟及正常退出时批量提交。按样本年龄，近 1 小时保留 5 秒粒度，其后至 1 天、7 天、30 天、365 天分别为 1 分钟、5 分钟、15 分钟、1 小时。每个 UTC 时间桶保留一个真实样本及原时间戳，不插值，不补齐低频数据。降采样可能略过瞬时峰值。异常退出可能丢失未提交批次。运行中写入失败时概览提示异常，最多缓存最近 180 条待写样本，下次批处理重试。启动时独立库异常的处理见[数据库说明](database.md#历史指标库)。

## 应用导航与个人收藏

HOME-002 的独立页面为 `/navigation`。面板管理员设置公共名称、分组、组内顺序、描述、本地图标和至少一个内外网地址。分组按名称排列，组内按顺序值升序，同值按名称、编号排列。编辑分组可移动链接。删除前确认对全部收藏的影响，删除后无法从面板撤销。

所有面板账户均可收藏和取消收藏，概览仅展示本人收藏。默认内网，手动切换的访问模式在两个页面共用，缺少对应地址时不自动回退。重新进入或刷新可查看其他账户的变更，打开前重新读取记录。断线后可刷新重试。只填写可信的 HTTP 或 HTTPS 网页，地址对所有登录账户可见，禁止包含令牌、口令等秘密。面板不检测可达性、不加载远程图标、不判断目标网站可信度。

## 计划任务清单

TASK-001、HOME-001。两种角色从概览或左栏进入 `/tasks`，每页 50 项。近期任务仅取当前活动且下次执行时间晚于快照时间的前 5 项，同一时刻按单元名排序。开机启用和当前活动相互独立。时间按浏览器本地时区显示。页面可见时每分钟或到达最近执行时间时重新查询。无权限时隐藏旧结果并停止轮询。

native 由普通账户通过系统 D-Bus 合并已加载的系统级定时器与单元文件，按名称去重，跳过别名。LoadUnit 只加载配置，不启动任务。读取 Timer 的日历、相对时间、时钟或时区变化规则，按 systemd 提供的实时时钟和单调时钟期限取最早值。单源失败、超时或有缺项时保留可核实字段，双源失败提示重试。mock 使用明确标注的合成清单。清单读取不涉及脚本、日志、服务命令或 Helper，不改变调度。

当前归属约定仅供只读展示。已确认来源且不在 qishu- 命名范围内的定时器为外部创建。栖枢管理要求同名 qishu- 定时器和服务位于 /etc/systemd/system，生效定时器路径、ID 与目标服务匹配，两个文件均为 root 拥有、组和其他账户不可写的单链接普通文件，无符号链接，首行均为 `# Managed by Qishu`（LF 行尾）。证据不足为归属未知。后续创建和导入须核对该约定，不能据展示标签授权写入。

2026-12-13 隔离验收通过。合成回归见 internal/modules/tasks（万项、同刻、缺项、私有 D-Bus）、internal/httpapi（读取中撤销会话）和 web/src/features/tasks（分页、空、部分、失败和权限）。`make check` 通过。

- 在一次性无网卡 QEMU/KVM 来宾（Debian 13.8，systemd 257.13 为 PID 1）中用 nobody 调用 `tasks.New("native")`，测试服务仅执行 /usr/bin/true。对照 `systemctl list-unit-files --type=timer` 的 14 项和 `systemctl list-timers --all` 的 13 项，清单共 14 项，含发行版 apt-daily.timer 和未加载的 off.timer。后者经 `systemctl show` 核实为 inactive、每小时一次，单元文件 disabled，清单下次时间不适用。
- 按 6 至 1 分钟倒序用 systemd-run 创建临时定时器。清单显示外部创建、活动、开机启用不适用，近期依次为 rt1.timer 至 rt5.timer，与原生顺序一致。第二次仅保留两项临时定时器，另两项小时规则经 show 核对目标、路径和相同的 15:00 UTC 到期时间。双文件带标记的 qishu-marked.timer 排第三，归属栖枢管理；无标记的 qishu-other.timer 排第四，归属未知，快照提示不完整。两项均活动且开机禁用。
- Chromium 在英文深色 1280 × 720、中文浅色 1440 × 900 分别回放两份来宾快照，逐行核对首页和全清单顺序。两组另用只读会话和 51 项合成数据验证键盘进入清单、翻页和重试，覆盖加载、空、部分、503、断网、403 隐藏旧内容及恢复。浏览器使用拦截响应，未在来宾部署完整 Web 服务。导入另由 TASK-003 验收。

## 执行历史与日志

TASK-006、TASK-007。在计划任务清单选择定时器旁的“执行历史”，查看其当前目标服务的执行历史。包含手动启动及其他来源对同一服务的启动，不能据此认定触发来源。目标服务发生变化后，旧执行不可用于读取新服务日志。Helper 离线时仅显示该定时器已保存的摘要，并标为部分可用。详见[读取边界](security.md#helper-诊断)及[保留期](database.md#执行记录保留期)。

native 启动时及每 5 分钟逐项核对，详情每 5 秒刷新。每次最多核对最近 4000 条服务管理事件。以明确的停用成功、失败或停止完成事件核实结果，启动完成不代表执行成功。停止完成优先于停止过程中的信号失败。缺少结束证据时结果未知，正常退出码无法核实时留空，信号编号不作退出码。采集前已轮转的记录可能无法恢复。管理员选择执行 ID 后每 1.5 秒重新获取最近 200 条输出，短时间内大量输出可能超出窗口。仅显示可识别状态和进度，如 progress 20%，其余内容隐藏。页面不保留日志缓存供离线回看。

### 隔离验收

- 无网卡 QEMU/KVM Debian 13、systemd 257。普通 qishu 账户通过真实 Unix Socket 向独立 Helper 查询外部定时器及不同名目标服务。无害脚本运行中输出进度与合成令牌，核实进度保留、令牌隐藏。依次正常退出、退出 7、执行中停止，核实时间、结果及退出码 0、7、缺省。轮转并清理后已查看的输出标记过期，停止 Helper 后摘要仍可查且标记不完整。
- 来宾第二个服务与原执行 ID 组合无输出。普通账户使用 httptest 调用实际 HTTP 处理器，合法查询 200、跨任务 404、读取中撤销会话 401。合成回归覆盖只读账户 403、目标替换、保留期限及清理。未在来宾中启动完整 HTTPS 监听。
- Chromium 拦截合成响应，中文浅色 1280 × 720、英文深色 1440 × 720，键盘进入执行记录和日志，验证加载、空记录、503 与键盘重试、部分可用、耗时、过期、断流、访问被拒后停止刷新及只读直达。未做高频输出压力测试。
- 返修合成回归从 008 库升级到 009，核对渠道配置、投递结果和试发关联保留。HTTP 和组件测试覆盖完整空列表、不完整且无摘要时的 503、重试及存量摘要降级。仅有退出码 0 而无终止事件时仍为未知。本轮未重跑虚拟机和浏览器验收。

## 计划任务编辑

TASK-002、TASK-003 创建编辑部分、TASK-005 普通用户部分。native 管理员从计划任务清单新建或点击栖枢管理的任务名。选择主机时区下的分钟、小时、每日、每周或每月计划，也可直接输入单行 systemd 日历。以 systemd-analyze calendar 的未来五次为准，过期拒绝，有限计划不补齐。开机后按 OnBootSec 延迟 1 至 86400 秒，当前开机已过该时间时可能立即执行。仅日历可选 Persistent，默认关闭。开启后定时器重新活动时错过多次只补一次。Web 和 Helper 启动不重启定时器。

- 使用 qishu- 加小写字母开头的 1 至 40 个小写字母、数字或下划线和 .timer。仅编辑当前格式、活动且已开机启用、对应服务空闲的任务。外部导入、root 和版本恢复另行验收。
- 本机账户来自 /etc/passwd，用户名和数字 UID 唯一，UID 和主组 GID 均在 1000 至 60000，排除 root、qishu、与 Web 共用 UID 或主组的账户以及使用 false、nologin 的账户。单元固定数字 UID/GID。脚本继承该用户的附加组权限，保存前用 id 核对。回收系统账号前先核对并停用相应任务，避免 UID 重用。
- /bin/sh 在线脚本最多 32 KiB，按内容摘要保存在 /etc/qishu/tasks/，root 0600。按部署规范预置 root 持有的 /etc/qishu，Helper 逐层确认目录可信后才创建 tasks，遇到符号链接、扩展 ACL 或组及其他用户可写时拒绝写入并保留原样。systemd 通过 LoadCredential 提供给服务，不依赖面板。旧脚本及发布失败后未引用的脚本保留。引用限 /opt 下可公开读取的 .sh 文件，目录可遍历，单链接、无符号链接、root 持有、组和其他用户不可写、无扩展 ACL。只读引用，外部管理员后续变更会影响执行。
- 读取、修改均按固定模板重建并比较双单元、脚本和身份。检查有效路径、单元 ID、目标服务、附加配置和重载状态。保存时复核 revision，拒绝覆盖冲突。编辑在停止调度前后两次核对服务，仅接受 inactive 或 failed 且无主进程、控制进程和排队作业的状态。交换文件并检查旧内容，重载并核实后启动。新任务先核实再添加 timers.target.wants 链接。失败仅撤回仍匹配本次写入的文件，尝试恢复原调度。避免其他管理员同时写入。
- 结果未知、Helper 中断或仅留下 pending 审计时，先查 systemctl is-active 和 is-enabled，再用 systemctl show 核实 timer 的 Unit、TimersCalendar、TimersMonotonic、Persistent 和两个单元的 FragmentPath、DropInPaths、NeedDaemonReload，核对服务 User、Group、ExecStart 及磁盘权限、摘要和实际运行记录。保留现场，先隔离非预期调度，再人工恢复。恢复配置不能撤销已执行脚本的效果。

### 隔离验收方法

2026-12-13 使用一次性普通 debian:13-slim 容器准备来宾，未使用特权容器或宿主系统总线。可按以下方式复用，全部安装和账户操作仅在临时容器或来宾执行。

1. 安装 systemd-sysv、dbus、linux-image-cloud-amd64、cpio、acl。创建独立 qishu 系统用户和组及 UID 1000 的合成普通账户。将 /boot/vmlinuz-* 单独复制为 kernel，使用 cpio -o -H newc 打包 etc、usr、var、root、home、bin、sbin、lib、lib64 和空的 dev、proc、sys、tmp、run，保留 UID，略过缓存及内核模块。再安装 qemu-system-x86。
2. 另建覆盖层，init 链接 /lib/systemd/systemd，放入静态构建的二进制、仓库双服务、合成配置及挂入 multi-user.target.wants 的一次性验证服务。输出到串口，结束后关机。将覆盖层用 cpio -o --owner=0:0 -H newc 打包，顺序拼接两份归档为 root。仅挂载临时产物目录，执行以下命令，销毁容器和归档即清空来宾。

```sh
timeout 110 qemu-system-x86_64 -machine accel=tcg -cpu max -m 1024 \
  -nodefaults -no-reboot -nic none -nographic -serial stdio \
  -kernel kernel -initrd root -append 'console=ttyS0 quiet rdinit=/init random.trust_cpu=on'
```

3. Debian 13、systemd 257.13 下 Web 为 qishu，普通 qishu 身份调用 Helper。五种日历预设各返回五次，2090 年单次仅一项，错误表达式被拒。每十秒日历的预览包含原生下次时间，在线脚本及开机延迟引用脚本均记录 UID 1000。停止定时器超过 22 秒，避开下个正常触发点后启动，执行数从 1 增至 2，重启 Web 和 Helper 后仍为 2。验证了定时器离线，未模拟整机断电或文件系统崩溃。
4. 编辑为 daily 成功。打开后外部追加注释，保存返回 timer_changed 且原注释保留。另对定时器增加 tester 只读 ACL，打开被拒，getfacl 核对条目仍在。root 和符号链接引用被拒。额外服务配置覆盖 User 为 root 时新单元撤回，原生状态 not-found、inactive。浏览器使用 Chromium 1280 × 720 拦截请求提供合成响应，四种中英和深浅组合均通过键盘进入、预览、确认、保存、403 清除脚本及只读入口检查。未串联来宾和真实浏览器。回归用例见 internal/modules/tasks、internal/httpapi 和 web/src/features/tasks。

### 计划任务编辑第一轮返修验收

基线 e27f3b2。一次性无网卡 Debian 13 来宾使用 systemd 257.13、仓库 Helper 单元和 qishu 身份的合成客户端。

- 在 /etc/qishu 加入 tester 只读及遍历 ACL，保存返回 unsafe，条目保留，未创建 tasks。移除测试 ACL 后用空连接占用 Helper 一秒，另发 200 毫秒期限的保存。客户端报告 unknown，核对脚本目录和定时器均未创建。
- 正常保存后，stat 确认 /etc/qishu/tasks/ 下脚本为 root 0600。手动启动退出码为 1 的服务，核对 failed、MainPID 和 ControlPID 均为 0、Job 字段存在且为空。未执行 reset-failed，直接打开并改为记录 UID 的脚本，保存成功，再启动得到 1000。
- make check 通过，含 33 项前端测试。Helper、任务及 HTTP 包通过 go test -race。合成测试覆盖排队作业和缺失字段拒写、Web UID 别名、HTTP 空数组、无普通用户及附加组提示。本轮未在来宾强制制造停调度瞬间的并发触发，未重跑浏览器和离线补执行场景。

### 计划任务编辑与历史集成验收

基线 345fdca。合成测试覆盖同一 Helper 的诊断、历史、日志与编辑帧分流，核对 300 字节和 256 KiB 边界。组件测试从受管任务行分别点击任务名和执行历史，核对只读用户可进入历史、直达编辑地址不加载编辑器。make check 和 Helper、任务、HTTP 包的 go test -race 通过。本轮未重跑隔离来宾或真实浏览器。
