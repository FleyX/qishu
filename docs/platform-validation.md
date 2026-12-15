# CORE-013 多平台回归

2026-12-16，基线 `0e9d3d9`。**待验收**。Debian 13 AMD64 完成默认自动化回归。没有获准使用的隔离 ARM64 主机。两版 Ubuntu 只验证容器用户空间。四列均不能据此声明整机兼容。下表只列本次实际运行通过的范围，前序来宾和桌面记录另列。

| 功能 | Debian 13 AMD64 | Debian 13 ARM64 | Ubuntu 24.04 LTS AMD64 | Ubuntu 26.04 LTS AMD64 |
|---|---|---|---|---|
| UX-001 全局搜索 | 组件、搜索词匹配 | 仅内嵌构建，交互未跑 | 组件、搜索词匹配 | 组件、搜索词匹配 |
| UX-002 仪表盘 | 组件、布局接口 | 仿真布局接口，组件未跑 | 组件、布局接口 | 组件、布局接口 |
| ALERT-005 消息 | 五渠道回环、目标限制 | 仿真五渠道回环 | 五渠道回环、目标限制 | 五渠道回环、目标限制 |
| CORE-012 面板状态 | 导出、备份、恢复、清除 | 仿真加密备份、恢复、清除 | 导出、备份、恢复、清除 | 导出、备份、恢复、清除 |
| FILE-001 文件 | 临时目录、来宾挂载、组件 | 仿真目录和挂载 | 临时目录、组件 | 临时目录、组件 |
| FILE-002 文本 | 保存冲突、来宾挂载、组件 | 仿真保存冲突和挂载 | 保存冲突、组件 | 保存冲突、组件 |
| ZFS-008 池生命周期 | 合成初始化、建池、导入导出、销毁 | 仿真合成池测试 | 合成池测试、组件 | 合成池测试、组件 |
| ZFS-009 高级管理 | 合成扩容、加密、升级 | 仿真合成高级管理测试 | 合成高级管理测试、组件 | 合成高级管理测试、组件 |
| CORE-013 综合 | 全库检查、独立内核定向测试 | 交叉构建、独立内核定向仿真 | 七包、前端、启动 | 七包、前端、启动 |

## 环境及复验

所有对象、密钥、会话、消息和文件均为临时合成数据。使用官方基础镜像，复制测试材料，不挂宿主目录、设备或 Docker 套接字。仅为准备依赖联网，来宾、Ubuntu 正式复测和 Debian 内嵌长测均断开外网。各容器共享 Linux 6.18.66-2-cachyos-lts。容器及来宾的普通测试使用 UID 1001，来宾挂载用例单独使用来宾 root。容器不能验证发行版内核、systemd、AppArmor、OpenZFS 模块或设备驱动。

1. 在干净基线准备 Go 1.27.5、Node 26.13.1、pnpm 12.21.0、Python 3、GNU Make。按 [README](../README.md) 执行 `make setup` 和 `make check`。本机及 Debian 13.8 slim 容器均通过，含契约、静态检查、3 项监控脚本测试、Go 全库、56 个文件 209 项 Vitest、前端生产构建和内嵌二进制。容器使用 `go mod vendor` 生成的临时依赖、CGO_ENABLED=0 和 Python 3.13.5。构建有大分块提示。
2. 构建后按下列命令生成两套测试程序。在 Ubuntu 24.04.5 和 26.04.1 容器准备 Python 3、有效的独立合成 machine-id、可写临时目录和回环，断开桥接网络。分别复制 AMD64 产物，在临时目录逐个运行 `./包名.test -test.v`，核对每个退出码及跳过项。两版另复制相同的 web 源码及已安装的 AMD64 依赖，以 Node 26 和随工具复制的 Debian libatomic 执行 `node node_modules/vitest/vitest.mjs run`，各 209 项通过。未验 Ubuntu 从源码安装工具链。
3. 在私有 0700 空目录设置 QISHU_DATA_DIR 和 QISHU_MODE=mock。从标准输入给 `qishu admin-init owner` 一行随机测试密码，再执行 `qishu db-check`。两版 Ubuntu 及两架构 Debian 来宾均返回 schema_version=13、integrity=ok。两版 Ubuntu 启动 `qishu serve`，回环 GET /api/health 得到 status=ok 后停止。未接入真实 Helper。

```bash
set -e
out=$(mktemp -d)
for arch in amd64 arm64; do
  mkdir "$out/$arch"
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -tags embedded -trimpath -o "$out/$arch/qishu" ./cmd/qishu
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -c -o "$out/$arch/" ./internal/{app,httpapi,helper,modules/{auth,backup,directories,zfs}}
done
```

### Debian 独立内核

参照[联合验收脚本](../tests/joint/run.sh)的隔离方式，另用临时 initramfs，不运行共享业务脚本。将对应架构的 Debian 13.8 slim 根目录、Python 3.13、busybox-static、合成机器标识、应用和七个测试程序打包成 newc。使用 Debian linux-image 6.12.121 对应架构内核。断网容器中以普通用户运行 QEMU 10.0.13，`-accel tcg -cpu max -m 2048 -smp 2 -nic none -nographic -no-reboot`，指定 kernel 和 initrd。AMD64 用 x86_64 和 ttyS0，ARM64 用 aarch64、`-machine virt` 和 ttyAMA0。无宿主盘、目录或网卡透传。

启动脚本挂载 devtmpfs、proc、sysfs，启用 lo，导出 PATH=/usr/bin:/bin。用 setpriv 切换普通身份，运行 backup、directories、zfs 默认测试。其余按下列测试名用 `-test.run` 筛选，检查实际命中和退出码。仅在可丢弃来宾内以 root 补跑下列挂载测试，结束关机并删除临时介质。

- app 覆盖 ScheduledBackup、Restore、RestoreInterrupted、PanelReset、ResetInterrupted。
- auth 覆盖 MessageChannels、AmbiguousReceipt、EncryptedBackup、FileGrants、SearchRevocationStopsWork、InitializationReauth、PoolCreationReauth、ExpansionConfirmation、KeyChangeReauth、UpgradeReauthentication。
- httpapi 覆盖 Authentication、AccountAuthorizationAndAudit、BackupAccess。helper 使用 `Test(Transfer|File|Key|Pool|Expansion)`，含 FileStreamHTTP。
- `QISHU_TEST_MOUNT_NS=1 QISHU_TEST_FILE_IDS=1 ./directories.test -test.v -test.run 'Test(Isolated|EditorMount)'` 核对嵌套挂载、属主、流式传输、跨挂载复制与移动、文本编辑。另在本机私有用户及挂载命名空间 `unshare -Urnm --map-auto` 通过这五项。

### 计数、异常与复测

- Debian AMD64 在构建后断网，再运行 `QISHU_TEST_ACCESS_TIMEOUT=1 go test -tags embedded -count=1 -v ./...`，446 个顶层测试通过，含 120 秒访问回退，17 个跳过。五项文件挂载另验。装齐 acl、systemd、dbus-daemon、openssh-client 后，TestACLPreserved 和 TestCalendar 通过。TestPrivateBus 首次 EOF，TestSSHCredentials 返回 unknown，dbus-daemon 明确报告 UID 1001 无账户记录。在容器补建该普通账户后两项重跑通过。余下八项需另备 Samba 身份及 SMB 夹具、四项受控软件源与升级环境、Rclone 和 Shadow Copy 来宾，本次未跑。
- Ubuntu 两版各七包全部退出成功，各 244 个顶层测试通过，跳过访问长测和五项隔离挂载。Ubuntu 24.04 首轮空 machine-id 使五项备份相关测试拒绝，缺 Python 导致 TestRestoreSharedReplicaValidation 无法启动。另建容器补齐后重跑七包。仅在一次性容器内生成随机非零的 32 位小写十六进制机器标识，禁止复制或修改真实主机标识。Ubuntu 26.04 首次下载索引校验失败，改用官方 main 重新验证后安装依赖。
- ARM64 先用 qemu-aarch64 用户态试跑。缺机器标识、Python 和异架构子进程执行环境，未计为通过。改用完整内核来宾，首次 CLI 因状态目录未准备而拒绝，按要求创建后通过。TestStreamTransfer 首轮返回 stale，来宾中同一二进制用 `env -u PATH` 可复现，恢复 PATH 后通过。该用例的模拟挂载检查通过命令名执行 true。重跑目录包及五项隔离挂载通过。两种架构均未在本轮加载 ZFS，来宾内的 ZFS 测试使用合成输入。
- AMD64 三个目标环境的文本组件测试通过，但 jsdom 中 CodeMirror 测量文本时输出 getClientRects 不可用，无法据此判断真实布局。TestMessageChannels 本轮未复现间歇性 unavailable 失败，未更改超时或投递策略。

## 各模块如何核对失败与恢复

下表中间列为**本次合成回归**的复验方法及断言。右列仅引用**前序**证据，列出的待验场景不能从其他架构、同类拓扑或组件推断。三种 AMD64 用户空间均运行组件测试，ARM64 未运行浏览器或组件测试。

| 编号 | 本次复验与失败后核对 | 前序证据与仍需实测的场景 |
|---|---|---|
| UX-001 | GlobalSearch 和 catalog 测试用 Ctrl+K、跨语言关键词和模糊账户名查找。来源失败显示不可用，降权后不能按旧结果跳转。 | [桌面合成](frontend.md#ux-001-全局搜索)已验方向键、回车、Esc 和中英深浅主题。待接真实 Helper，复核撤权和搜索前后物理盘休眠状态。 |
| UX-002 | Home 测试隐藏组件后取消请求。TestAccountAuthorizationAndAudit 写入布局，拒绝无效布局，切换账户再读回各自偏好。 | [桌面合成](frontend.md#ux-002-仪表盘布局)已验拖动、键盘和来源错误。待同账户跨浏览器、真实会话降权、采集负载和物理盘休眠核对。 |
| ALERT-005 | TestMessageChannels 对企业微信、钉钉、飞书、Telegram、Bark 逐一使用本地 TLS 接收端，核对接受、拒绝、缺少明确回执、超时、试发标记、重复抑制、免打扰和恢复记录。 | [目标授权和回执](backend.md#alert-005-内网通知目标)另有地址变化与重定向限制。五种渠道均未提供获准测试的真实接收端，真实接受、拒绝、超时及恢复送达全部待验。 |
| CORE-012 | TestScheduledBackup、TestRestore、TestPanelReset 及中断用例检查错钥、损坏、异机、空间不足和切换失败。保留原件，未决时停服核对 old、new 和活动文件。清除中断不自动回滚。成功后拒绝旧会话，独立密文仍能解包。 | [恢复与清除记录](database.md#core-012-恢复验证)使用哨兵。[停服流程](deployment.md#core-012-本机停服恢复)仍需真实离线介质、满盘、掉电、systemd 并发及原生业务核对。逐项比较 Linux/Samba 身份、保留编号、任务和脚本、共享、用户文件、ZFS 密钥与独立保护凭据，恢复后重新授权目录及核准外发。 |
| FILE-001 | 撤权中止搜索，嵌套挂载拒绝越界。TestStreamTransfer 取消覆盖保留原文，从头重传。TestTransferMultiple 与 TestTransferSourceRemaining 核对失败保源及部分删除。历史损坏拒绝恢复，递归改权只核对已生效范围。 | [隔离文件操作](frontend.md#file-001-文件管理)和[传输](frontend.md#file-001-局域网文件传输)待真实双服务、ext4/XFS/ZFS、物理唤醒、阻塞调用、大文件局域网中断、真实保存对话框、满盘、掉电和瞬时替换。 |
| FILE-002 | TestTextEditor、TestEditorACL、TestEditorPublishRevalidation 核对编码、链接、ACL 和提交前变更。组件冲突取消后保留草稿，另存或重新核对再覆盖。 | [桌面合成](frontend.md#file-002-文本编辑)已验编辑界面的键盘操作。待双服务直连、原生文件系统、实际落盘、断电与最终系统调用间替换。 |
| ZFS-008 | TestPoolRestrictions、TestTransferIdentity、TestTransferDependencies、TestDestroyProtected 核对身份和依赖变化阻断。结果不明按 GUID、成员、标签、挂载和审计只读回查，不自动重新初始化、导入或销毁。 | 前序虚拟盘已验[逐盘初始化](backend.md#zfs-008-逐盘初始化)、[单盘、Stripe、Mirror、RAIDZ1/2/3 和含日志、缓存、热备的多组建池](backend.md#建池隔离验证)、[三种导入与安全导出](backend.md#建池与导入导出握手联验)、[单盘销毁](backend.md#zfs-008-销毁存储池)。一次强制关机缓存盘 I/O 报错，重演未复现。多盘销毁、临时导入重启、物理休眠及热拔插、外部换盘、部分写入、断电和真实网络丢包待验。 |
| ZFS-009 | TestExpansionEvidence、TestGrowthEvidence、TestReflow、TestKeyOperations、TestFeatureEvidence 核对容量、重排、密钥和特性证据。中断后按原 GUID 对照拓扑、扫描和审计，证据不足保持未知，不重放。 | 前序来宾已验[新增 VDEV、镜像转换及增加成员](backend.md#zfs-009-数据-vdev-扩容)、[换大盘及 RAIDZ1/2/3 扩宽](backend.md#逐盘换大盘与-raidz-扩宽)、[错误口令后仍锁定](backend.md#zfs-009-原生加密)、[升级后 44 项特性及票据重放拒绝](backend.md#池特性验证)。重启面板服务不等于重启主机。仍需跨重启锁定、真实休眠、热拔插、并发改池、写入中断、响应丢失与审计对照。 |
| CORE-013 | 对照环境、退出码、跳过名和首次失败。容器缺依赖先修复夹具再按原断言重跑。 | 无明确隔离的 ARM64 实机。Ubuntu 缺独立内核及原生双服务联验。Debian AMD64 未重跑前序原生 ZFS、浏览器直连双服务及物理故障演练。 |

后续在每台明确隔离的目标机记录内核、文件系统、OpenZFS 和工具版本，先建立一次性数据及校验摘要。逐项比较成功、拒绝、响应丢失后三种状态下的原生结果、数据摘要和审计。只在新建可丢弃设备上按[安全规范](security.md)演练写入，不能确认归属时停止。涉及永久变更时重新核验操作者和目标，禁止自动重试。按[验收规范](validation.md#phase-8-多平台验收)追加证据，不改变前序未验结论。
