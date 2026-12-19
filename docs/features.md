# 功能清单

[路线图](roadmap.md)定义阶段验收条件。编号永久保留，新增事项按模块递增。P0 为阶段核心，P1 为常用增强，P2 为可延后内容。完成实现、验证和文档同步后才勾选。按标题继承阶段。

2026-12-16 [Debian 13 来宾回归矩阵](vm-regression.md)按编号区分了页面检查、接口联验、原生对照和覆盖缺口。[第二轮深度验收](vm-regression.md#第二轮深度验收)补充故障注入、数据校验、并发、恢复与观察模式。

## Phase 0 · 工程骨架

- [x] BASE-001 P0 本机 Web 生命周期、模式校验、健康接口和 Helper 禁用入口
- [x] BASE-002 P0 中英桌面布局、主题、收起侧栏与空白概览
- [x] BASE-003 P0 开发代理、嵌入式构建、测试和工程规范

## Phase 1 · 基础运行

见[逐项验收记录与未覆盖范围](validation.md)和[手动部署](deployment.md)。

- [x] CORE-001 P0 面板配置加载、校验和本地数据目录权限（见[启动配置](development.md#启动配置)）
- [x] CORE-002 P0 SQLite、sqlc、迁移及[升级失败恢复](database.md)
- [x] CORE-003 P0 Unix Socket 对端校验与特权动作白名单（见[端点诊断](security.md#helper-诊断)）
- [x] CORE-004 P0 双服务运行身份、生命周期与隔离测试（见[双服务](development.md#双服务)）
- [x] CORE-005 P0 后台操作 ID、状态查询、取消边界和跨页进度（见[后台操作](development.md#后台操作)）
- [x] CORE-006 P0 SSE 多主题订阅、重连和快照恢复
- [x] CORE-007 P0 内部 OpenAPI 契约与前端类型生成
- [x] CORE-008 P0 隔离模拟与原生数据源，覆盖空、降级、失效及大规模资源（见[容器测试](development.md#docker-隔离测试)）
- [x] CORE-009 P0 启动只读扫描、可管理范围与 doctor 诊断（见[环境扫描](development.md#环境扫描)）。软件依赖扩展及[首页提醒](ui-overview.md#core-009-基础依赖提醒)、[业务页面联动](ui-system.md#core-009core-010-业务页面联动)已通过合成检查，待隔离 Debian 13 原生联验
- [x] CORE-010 P1 [单项和批量缺失依赖安装预览、确认与功能复扫](package-preview.md#缺失依赖安装)（[隔离虚拟机受控源双服务联验](package-preview.md#安装恢复联验)通过，使用合成包）
- [x] CORE-011 P0 编辑冲突、配置差异、受限版本历史与恢复校验（见[策略编辑与恢复](development.md#面板设置与恢复)）
- [x] CORE-014 P1 [隔离来宾只读观察模式](deployment.md#只读观察模式)（[生产手动入口](deployment.md#手动部署生产实例)已核验旧只读实例切换管理模式及双服务健康检查，未做生产业务验收，[双服务限制、页面与恢复联验](vm-regression.md#第二轮深度验收)）
- [x] AUTH-001 P0 本地初始化管理员、密码登录、退出与命令行重置
- [x] AUTH-002 P0 管理员和只读用户，接口及事件鉴权（见[面板账户权限](security.md#面板账户与审计)）
- [x] AUTH-003 P0 [可调登录限流、会话过期](development.md#面板设置与恢复)、CSRF 防护与密码、角色及账户状态变更撤销（含[订阅失效](development.md#后台操作)）
- [x] AUTH-004 P0 自签名 HTTPS、监听地址重试和可信反向代理（见[限时回退](development.md#访问配置待确认)）
- [x] AUTH-005 P0 操作风险分级、重新认证、审计及脱敏（见[账户操作](security.md#面板账户与审计)）
- [ ] AUTH-006 P1 会话设备列表、主动撤销、登录历史与异常通知

## Phase 2 · 概览与监控

见[隔离虚拟机验收结果与复验流程](monitor-validation.md)、[实时概览](development.md#实时概览)和[历史监控](development.md#历史监控)。物理盘休眠、温度与近期计划任务入口仍未验证。

- [x] MON-001 P0 主机、内核、运行时间与资源概览
- [x] MON-002 P0 CPU、内存、负载和实时趋势
- [x] MON-003 P0 网卡吞吐及磁盘 I/O
- [ ] MON-004 P0 [温度、设备电源模式、休眠检测、过期状态和采样策略](monitor-validation.md#disk-002-与-mon-004-单次检测)
- [x] MON-005 P0 历史指标独立存储、批量写入与自动降采样
- [x] MON-006 P1 时间范围、图表联动、保留期限与关闭历史
- [x] MON-007 P1 空闲 CPU、内存和写入量基准验证
- [x] HOME-001 P0 健康摘要、异常、容量和[近期任务入口](development.md#计划任务清单)
- [x] HOME-002 P1 [手动应用链接、分组、收藏和内外网地址](development.md#应用导航与个人收藏)

## Phase 3 · 任务与通知

- [x] TASK-001 P0 [systemd timer 清单、归属和下次执行时间](development.md#计划任务清单)
- [x] TASK-002 P0 [可视化日历、开机计划、时间预览及补执行](development.md#计划任务编辑)
- [x] TASK-003 P0 [创建和编辑独立 timer、service 及脚本](development.md#计划任务编辑)、[逐项导入](development.md#任务导入隔离验收)
- [x] TASK-004 P0 [调度启停、手动运行、停止本次执行与删除确认](development.md#计划任务执行控制)，含[导入和成功依赖联合验收](development.md#导入和成功依赖联合验收)
- [x] TASK-005 P0 [脚本版本、普通运行用户选择和 root 强确认](development.md#脚本版本与-root-授权)
- [x] TASK-006 P0 [执行历史、退出码、耗时与缺失记录说明](development.md#执行历史与日志)
- [x] TASK-007 P0 [实时与历史 journald 日志及脱敏](development.md#执行历史与日志)
- [x] TASK-008 P1 [超时、并发保护、重试和成功依赖](development.md#计划任务重试与成功依赖)
- [x] TASK-009 P0 [面板停用、卸载后独立执行验证](development.md#重试与独立执行隔离验收)
- [x] ALERT-001 P0 站内通知、已读管理及发送记录（见[通知中心](backend.md#alert-001-通知中心)和[保留期](database.md#通知保留期)）
- [x] ALERT-002 P0 Webhook 与 SMTP 配置、试发及失败反馈（见[渠道与隔离验收](backend.md#alert-002-外部通知渠道)）
- [x] ALERT-003 P0 资源阈值、持续时间、任务失败和恢复通知（见[告警隔离验证](backend.md#告警隔离验证)）
- [x] ALERT-004 P1 去重、免打扰、严重程度与渠道路由（见[告警隔离验证](backend.md#告警隔离验证)）

## Phase 4 · 存储

DISK-001 至 DISK-003、MON-004、ZFS-001 至 ZFS-009、PROT-001 至 PROT-007、FILE-001 和相关任务采用[主动读取与后台采集规则](backend.md#存储主动读取与后台采集)。合成回归覆盖转速未知、机械盘、局部失败、权限及空闲轮询。真实硬件与隔离部署待验。

DISK-001 至 DISK-003、ZFS-001 至 ZFS-009 的[池与数据集操作入口](ui-zfs.md)已用合成组件复核。真实会话、设备和写入中断仍按各项边界验收。

DISK-002 与 TASK-001 至 TASK-004、TASK-008 的[SMART 测试计划](backend.md#disk-002-smart-测试计划)已做合成回归，并在一次性 Debian 13 KVM 验证面板停用与卸载后调度、计划停用及外部任务隔离。真实介质待验。
DISK-002、MON-004、TASK-001 至 TASK-004、TASK-008、ALERT-003 与 ALERT-004 的[自检记录与失败告警](backend.md#disk-002-自检记录与失败告警)已用合成证据验证迟到报告、换盘、离线记录读取、跳过与去重，并复核[三标签](ui-disks.md#disk-002-自检记录)。真实设备最终报告和跨重启联验待验。

- [ ] DISK-001 P0 [物理磁盘、稳定标识、分区和挂载关系](backend.md#disk-001-物理磁盘清单)（[已验虚拟盘重启与身份缺失保护](vm-acceptance-disks.md)，待物理盘核对）
- [ ] DISK-002 P0 [SMART 健康、温度及主动检测](backend.md#disk-002-与-mon-004-磁盘健康)，含检测前电源模式与采样时间、[检测记录状态](ui-disks.md#disk-002-软件依赖与检测记录)、按需长短测与设备报告（[与 MON-004 联验](vm-acceptance-disks.md)，待硬件唤醒、报告及自检）
- [x] DISK-003 P1 [EXT4、XFS 查看及基础挂载管理](backend.md#disk-003-文件系统挂载)（[已验 Web 挂卸、拒绝及重启生效与撤销](vm-acceptance-disks.md)，[最终角色与恢复复核](vm-acceptance-final.md)）
- [ ] ZFS-001 P0 [池容量、健康、错误及 VDEV 拓扑](backend.md#zfs-001-已导入池)（[联合验收](vm-zfs-validation.md) 已验单盘池容量与拓扑，真实错误待验）
- [ ] ZFS-002 P0 [数据集树、属性来源与继承](backend.md#zfs-002-数据集树)（[联合验收](vm-zfs-validation.md) 已验属性来源、继承及保守跳过，物理休眠待验）
- [ ] ZFS-003 P0 [数据集创建与属性编辑](backend.md#zfs-003-数据集创建与属性编辑)及[删除保护](backend.md#zfs-003-数据集删除保护)（[联合验收](vm-zfs-validation.md) 已验属性、递归删除保护及响应丢失回查，写入中断待验）
- [ ] ZFS-004 P1 [ZVOL 创建、详情与容量管理](backend.md#zfs-004-卷管理)（[联合验收](vm-zfs-validation.md) 已验创建、同名替换拒绝及扩容回查，物理休眠及写入中断待验）
- [ ] ZFS-005 P0 [Scrub 执行、进度、历史及调度](backend.md#zfs-005-scrub-巡检)（[联合验收](vm-zfs-validation.md) 已复验 XFS 定时器共存及独立调度，重启后池历史、系统根池及真实介质待验）
- [ ] ZFS-006 P1 [ARC 监控与池事件](backend.md#zfs-006-arc-与池事件)和 [SMART 告警](backend.md#zfs-006-smart-告警)（[联合验收](vm-zfs-validation.md) 已验 ARC 与部分事件提示，SMART 告警及恢复待实机验证）
- [ ] ZFS-007 P1 [磁盘替换与 Resilver 进度](backend.md#zfs-007-磁盘替换)（已联验[三盘 RAIDZ1 和镜像主动及降级换盘](vm-acceptance-raidz1.md)，待物理换盘与休眠验收）

## Phase 5 · 数据保护

- [ ] PROT-001 P0 [快照列表与详情](backend.md#prot-001-快照列表与详情)、[手动创建与递归范围预览](backend.md#prot-001-手动快照创建)（[快照页合成复核](ui-protection.md#快照与策略)已通过，[隔离来宾](vm-snapshots-validation.md)已验手动及递归创建，卷和物理唤醒待验）
- [ ] PROT-002 P0 [定时快照](backend.md#prot-002-定时快照)、[保留策略与清理预览](backend.md#prot-002-保留与自动清理)（[快照页合成复核](ui-protection.md#快照与策略)已通过，[隔离来宾](vm-snapshots-validation.md)已验独立调度和原生清理，重启及跨周期保留待验）
- [ ] PROT-003 P0 [本地跨池全量及增量复制与结果验证](backend.md#prot-003-本地跨池复制)（[列表与调度编辑](ui-protection.md#复制任务弹窗)已做合成验证，实机编辑待验，[隔离双池](vm-acceptance-replication.md)已验递归、增量续传与独立执行，[来宾重启后增量已验](vm-regression.md)，物理休眠待验）
- [ ] PROT-004 P1 [SSH 推拉复制、凭据保护及中断处理](backend.md#prot-004-ssh-远程复制)（[独立凭据入口](ui-protection.md#复制任务弹窗)已做合成验证，[SSH 回环](vm-acceptance-replication.md)已验双向复制、增量续传、轮换与撤权，隔离双机及物理休眠待验）
- [ ] PROT-005 P1 [快照克隆与回滚影响分析](backend.md#prot-005-快照克隆与回滚)和[快照删除](backend.md#prot-005-快照删除)（[快照页合成复核](ui-protection.md#快照与策略)已通过，[隔离来宾](vm-snapshots-validation.md)已验克隆、回滚、批量与递归删除及部分失败，卷恢复和物理休眠待验）
- [ ] PROT-006 P1 Rclone 云同步、方向与删除风险提示（[远端连接与待验项](backend.md#prot-006-远端连接)，[双向传输与隔离验证](backend.md#prot-006-云同步任务)，[WebDAV 与 SFTP 回环验收](vm-rclone-validation.md)及[断连后重新预览与比对](vm-regression.md#第二轮深度验收)已通过，第三方云、成功依赖、失败告警与卸载保留待验）
- [ ] PROT-007 P0 [保护总览、最近成功、恢复点](backend.md#prot-007-保护总览)、[保护目标与超期告警](backend.md#prot-007-保护目标与超期告警)、失败告警及[恢复演练](backend.md#prot-007-恢复演练)（[独立演练入口](ui-protection.md#复制任务弹窗)已做合成验证，[隔离双池](vm-acceptance-recovery.md)已验保护目标、独立演练、空样本和证据中断，超期与恢复通知、失败告警和样本不匹配仅合成验证，来宾重启及物理休眠待验）

## Phase 6 · 用户与共享

[隔离 Debian 13 联合验收](vm-acceptance-shares.md)记录十项功能的客户端访问、故障恢复、停用与卸载结果以及合成测试边界。

- [x] USER-001 P0 Linux 用户和用户组、成员关系与 UID/GID
- [x] USER-002 P0 所有者及传统 Unix 权限，发现 ACL 时保护并提示
- [x] USER-003 P0 Samba 账户关联、启停和密码管理
- [x] SHARE-001 P0 统一配置接入预览，识别冲突并提示手动迁移
- [x] SHARE-002 P0 SMB 共享、路径、用户限制、读写与可见性
- [x] SHARE-003 P0 SMB 完整校验、重载、效果核实和失败恢复
- [x] SHARE-004 P1 Shadow Copy 快照命名与访问验证
- [x] SHARE-005 P0 NFS 导出、多个客户端及独立参数
- [x] SHARE-006 P0 NFS 导出冲突、重载、实际生效状态与恢复
- [x] SHARE-007 P1 共享配置历史与外部修改冲突演练

## Phase 7 · 系统管理

- [ ] SYS-001 P0 systemd 服务详情、启停、重启、开机状态与异常告警
  - 服务清单及七种受限操作已实现，见[隔离验证](backend.md#sys-001-隔离验证)。[服务告警](backend.md#sys-001-服务告警)已通过[独立来宾及合成浏览器验证](backend.md#sys-001-服务告警验证)，取消关注与面板主动停止豁免已补合成回归，无网来宾复现主动停止后时间戳为零，无法豁免。非零时间戳豁免、返工后完整投递链与真实浏览器会话联验待完成。
- [ ] SYS-002 P1 [进程资源、筛选、详情与终止确认](validation.md#sys-002-进程管理)
- [ ] SYS-003 P0 [系统日志原文查询、实时跟踪和筛选导出](backend.md#sys-003-系统日志)（已分层验证来宾和浏览器，完整链路待验）
- [ ] SYS-004 P1 [接口、地址、路由、流量与管理员监听查询](validation.md#sys-004-网络状态)
- [ ] SYS-005 P1 关机、重启与业务中断提示（[立即操作](backend.md#sys-005-立即关机与重启)、[一次性计划与外部计划只读](backend.md#sys-005-一次性电源计划)），已验[预约取消和立即重启](vm-regression.md)，关机待验
- [ ] SYS-006 P2 Debian 系统软件包[预览、更新与结果核验](package-preview.md)（[依赖安装恢复](package-preview.md#安装恢复联验)已联验，系统更新完整部署待验收）

## Phase 8 · 增强

BASE-002、UX-002、MON-004、DISK-003、USER-002、ALERT-003、ALERT-004、SYS-005 的[列表表单整改与待验范围](ui-forms.md)单独记录，沿用原功能验收状态。

- [ ] FILE-001 P1 受限路径浏览、搜索、[流式上传下载（合成数据及隔离挂载已验）](frontend.md#file-001-局域网文件传输)、[复制与跨盘移动（已做合成与隔离挂载验证）](frontend.md#file-001-复制与跨盘移动)、移动、重命名及权限、[回收站与历史版本（已做合成数据和隔离挂载验证）](frontend.md#file-001-回收站与历史版本)（[授权、浏览、创建、同盘移动、改权与目录内搜索已做隔离验证](frontend.md#file-001-文件管理)，[双服务上传下载及同名跳过已验](vm-regression.md)，其余待验）
- [ ] FILE-002 P2 [文本编辑、版本冲突及符号链接边界](frontend.md#file-002-文本编辑)（合成数据、隔离挂载和[双服务中文保存、旧版本及链接拒绝](vm-regression.md)已验，外部并发冲突与物理机待验）
- [ ] UX-001 P1 [Ctrl+K 全局搜索](frontend.md#ux-001-全局搜索)（合成验收通过，物理盘休眠待验）
- [ ] UX-002 P2 仪表盘布局与组件偏好（[账户布局与业务组件已合成验证](frontend.md#ux-002-仪表盘布局)，待实机核对按需采集及物理盘休眠）
- [ ] ALERT-005 P2 扩展消息渠道及投递测试（[内网通知目标](backend.md#alert-005-内网通知目标)及[五种消息渠道](backend.md#alert-005-消息渠道)已隔离验证，[回执超时分类已复验](vm-regression.md#通知回执超时缺陷)，五种渠道的真实投递待验）
- [ ] ZFS-008 P2 [池创建](backend.md#zfs-008-创建存储池)、[导入导出](backend.md#zfs-008-存储池导入导出)、[逐盘初始化](backend.md#zfs-008-逐盘初始化)和[销毁保护](backend.md#zfs-008-销毁存储池)（销毁已验隔离单盘双服务，三种导入与安全导出已验隔离单盘，建池与初始化已验隔离虚拟盘和合成界面，[建池与导入导出核准握手](backend.md#建池与导入导出握手联验)已验来宾双服务，核准顺序修复后已复验单盘导入导出，真实休眠及部分写入中断待验）
- [ ] ZFS-009 P2 [新增顶层 VDEV 与镜像扩容](backend.md#zfs-009-数据-vdev-扩容)及[逐盘换大盘与 RAIDZ 扩宽](backend.md#逐盘换大盘与-raidz-扩宽)已验隔离来宾和合成界面，[临时镜像故障重建与扩容](vm-regression.md#第二轮深度验收)通过，物理休眠及写入中断待验。[原生加密密钥](backend.md#zfs-009-原生加密)已验隔离来宾双服务、继承范围、审计、解密备份和合成界面键盘预览，跨重启锁定待验。[池特性兼容性检查与升级](backend.md#池特性验证)已验隔离来宾双服务及合成界面，物理休眠和中断待验。
- [ ] CORE-012 P1 [脱敏配置导出](backend.md#core-012-脱敏配置导出)、[手动加密备份](backend.md#core-012-手动加密备份)、[独立定时备份](deployment.md#core-012-独立定时备份)、[本机停服恢复](deployment.md#core-012-本机停服恢复)及[本机停服清除](deployment.md#core-012-本机停服清除)（[恢复](database.md#core-012-恢复验证)和[清除](database.md#core-012-清除验证)已做合成回归，[来宾瞬时计时器、密文损坏与恢复](vm-regression.md#第二轮深度验收)通过，正式日历计划、失败广播和原生业务联验待验）
- [ ] CORE-013 P2 [九项增强的多平台回归与复验步骤](platform-validation.md)（Debian 13 AMD64 自动化回归、ARM64 仿真及两版 Ubuntu AMD64 容器测试已有记录，ARM64 实机及原生联验待完成）
