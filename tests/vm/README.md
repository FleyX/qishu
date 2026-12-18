# Debian 隔离来宾复验

仅用于可丢弃的 Debian 13 来宾。先确认恢复点、SSH 主机密钥、来宾身份、空闲资源和维护窗口。不要在生产系统、共享环境或 CI 运行。测试产生会话、审计和历史，必须使用合成账户。所有命令在仓库根目录执行，禁止 Python 优化模式。

按[部署说明](../../docs/vm-deployment.md)准备私有 local/test 目录、admin.password 和部署产物。设置环境变量 QISHU_VM 为带端口 7380 的 HTTPS 私有 IPv4 源，无末尾斜杠。SSH 使用默认密钥，禁用个人配置。通过已核验的主机读取公开证书，禁止复制私钥。浏览器需已有 Playwright 和 Chromium，可通过 NODE_PATH 指向独立安装的模块目录，CHROMIUM_PATH 指定浏览器程序。

```sh
host=${QISHU_VM#https://}
host=${host%:7380}
ssh -F /dev/null -oBatchMode=yes -oStrictHostKeyChecking=yes "root@$host" \
  'openssl x509 -in /var/lib/qishu/https.pem -outform PEM' >local/test/vm-cert.pem
python3 -B tests/vm/api.py
python3 -B tests/vm/compare.py
node tests/vm/browser.cjs
python3 -B tests/vm/scenarios.py reader
python3 -B tests/vm/service.py
```

- API 脚本检查正常读取、未登录、缺少 CSRF 和退出失效。返回成功仅证明请求契约，业务数据另用 compare 对照。后者面向本轮 KVM 整盘、ZFS、iproute2 和标准内核环境。
- 浏览器脚本在新上下文中真实登录，逐页检查路径、正文、主题、语言、账户菜单及 Escape 键、页面异常和 HTTP 错误，最后退出。只允许同源请求。短暂观察不覆盖延迟失败与完整交互。
- reader 使用随机用户名，仅操作本次新建的只读账户。失败后核对账户与安全审计，切勿按名前缀批量删除。没有第三种面板角色。
- service 仅用于已批准系统写入的隔离 KVM 来宾。它独占创建随机命名的普通用户休眠服务，经过面板逐项启停、重启和调整开机状态，按原生状态核验。结束前核对文件身份与内容再删除。连接中断时按输出的单元名检查现场。

## 需要人工准备的写入场景

每次使用全新专用样本，先核实原生 GUID、挂载、目录内容、身份与面板授权。以下命令会写入并保留结果，不随默认测试启动。

1. 在全新的 qvsrc 池建 files 和 files/sub 两个数据集，无其他子项。执行 `python3 -B tests/vm/scenarios.py snapshot`，通过一次性唤醒及确认创建 qa1。用 zfs list 核对两条快照。跨池复制和换盘等原生操作须独立核实资源，脚本不猜测可擦写盘。
2. 将 files 挂载到 /mnt/qvsrc/files，使用支持 POSIX ACL 的测试文件系统、root 持有且普通用户不可写的目录。通过面板授权给专用普通账户及组。准备单链接普通文件 note，内容为 initial 加换行，另建指向 note 的符号链接 link。执行 `python3 -B tests/vm/files.py`。核对中文正文、1 MiB 上传样本及权限，撤销目录授权。重试前恢复初始样本。
3. 测试停止或结果不明时先核对原生状态和审计，不自动重放。清理只针对可证实为本轮创建的对象，先撤销计划、共享、目录授权，再核验快照依赖、池 GUID、盘标识及挂载。不能确认时恢复专用快照。不要复用上轮盘符。

本轮结果见[实机回归记录](../../docs/vm-regression.md)。

## 第二轮深度回归

仍使用已核实的隔离来宾和上述环境变量。单项执行，不将破坏性步骤纳入构建流程。运行前确认系统时间、快照、控制台、原生池与剩余空间，预留至少 3 GiB；同一时间只允许一轮涉及写入的验收。

| 命令 | 前置条件与边界 |
|---|---|
| `python3 -B tests/vm/load.py 600` | 6 个会话各每秒至多 1 次读取，统计端到端时延。避免与重启并行 |
| `python3 -B tests/vm/conflict.py` | 没有其他编辑者。两个新会话同时提交采样策略，检查 409，并按基线恢复 |
| `node tests/vm/browser.cjs accounts` | 仅普通模式，创建随机只读账户、禁用、启用、删除。中断后核实本次审计 |
| `node tests/vm/browser.cjs offline` | 浏览器中断新页面的首个事件流并短暂离线，恢复网络后等待实际重连 |
| `python3 -B tests/vm/observe.py` 和 `node tests/vm/browser.cjs observe` | 须先按[部署说明](../../docs/deployment.md#只读观察模式)启用观察模式。不会自动创建开关 |
| `bash tests/vm/lifecycle.sh isolated-kvm` | 需要本地 web 依赖、来宾 qishu 用户及已安装二进制。仅复制到普通用户私有临时目录，使用回环端口、临时凭据与一次性密钥。模拟子进程崩溃、保留策略、错误私钥、截断密文、非交互清除拒绝、停服恢复和数据库文件头损坏 |
| `bash tests/vm/backup_timer.sh isolated-kvm` | 使用本地 web 依赖和来宾 OpenSSL、systemd-run。在独占临时目录对照缺少证书和首次启动后的结果。停掉副本，以瞬时计时器备份，验证输出权限、解密恢复与数据库完整性。不会安装正式计划或发出终端广播 |
| `bash tests/vm/recovery.sh isolated-kvm` | 构建机与来宾同架构，来宾有 Rclone。合成夹具以普通用户运行，含实际 120 秒监听回退。凭据和原始日志不入库 |
| `python3 -B tests/vm/storage.py isolated-kvm` | **故障注入**。来宾需 OpenZFS、device-mapper、loop 和 OpenSSL。自动创建随机临时池，以本轮回环文件为唯一介质。会使其中一个设备持续报错并触发重建。仅为本轮临时数据集生成一次性密钥，验证锁定、拒绝错误口令和重新挂载。不要在其他设备上手动照搬命令 |

存储脚本通过 SSH 把原生状态与 API 查询分阶段对照，确认快照数量、降级及扩容。文件和池均只供本轮使用，不要并行操作临时池。异常断线后核对 zpool list、dmsetup ls、losetup 和挂载表。仅在确认归属后按池、映射、回环设备、临时目录的顺序清理，身份不明时保留现场并从来宾快照恢复。禁止通过盘符或前缀批量删除。

观察模式下还可通过已核实的 SSH 通道把 helper_probe.py 交给来宾的 `runuser -u qishu -- python3 -I -`。它独立验证 Helper 的服务列表与管理帧边界，不提交确认或操作真实目标。恢复普通模式后再运行 api.py、compare.py 和 service.py。

### 远端传输复验准备

PROT-006 按[云同步边界](../../docs/security.md#prot-006-云同步运行边界)准备独立源目录与仅监听回环的 Rclone SFTP 服务。采用两个独立非特权身份、一次性主机密钥与临时密码。仅当原 known_hosts 独立文件缺失时创建专用文件，禁止覆盖现有信任。密码用私有文件或标准输入传递。对端使用 `--dir-cache-time 0s`，确保能观察服务外创建的测试文件。限制带宽至每秒 2 MiB，传输 24 MiB 随机样本，在目标部分写入后停对端。核对 systemd 失败、原件及残留文件。重启接收端，检查覆盖计数，重新确认后逐字节比对。最后解除测试连接，核实新建资源归属再移除。回环结果不能外推到第三方云。
