# 后端规范

入口 cmd/qishu 只做参数分发与退出码处理。internal/config 负责默认值和启动校验，internal/app 负责组合、取消和有界退出，internal/httpapi 负责 Chi 路由与协议转换，internal/helper 保留特权边界。按需求在 internal/modules 下增加领域包。仅在有多种实现或测试边界时定义小接口。

## 内部协议

- 公开存活检查 GET /api/health，返回 `{"data":{"status":"ok"}}`。错误使用相应 HTTP 状态与 `{"error":{"code":"not_found"}}`。错误码稳定，用户提示由前端本地化。未知 API 禁止回退 HTML。
- 新业务接口先定义 [OpenAPI 契约](openapi.yaml)。在 web 下执行 `pnpm exec openapi-typescript ../docs/openapi.yaml -o src/openapi.d.ts`，make lint 用 --check 拒绝过期类型。
- GET /api/session 查询本人，POST 登录，DELETE 退出。POST /api/password 校验当前密码并撤销本人全部会话。写操作须带同源 Origin 和 GET /api/csrf 返回的 X-CSRF-Token 值，登录后重新获取。400 参数无效，401 凭据错误或会话失效，403 拒绝访问，429 限流，503 状态不可用。
- 会话返回 username 和 role（admin 或 reader）。仅面板管理员可 GET /api/accounts、POST /api/accounts 和 GET /api/audit。创建指定角色、账户名与 newPassword。其他操作带列表中的 id、username 和原 role，switch 将原角色切到另一角色。风险字段见[面板账户与审计](security.md#面板账户与审计)。确认不足返回 400 confirmation_required，密码错误为 401 invalid_credentials，目标不存在为 404 not_found，重名或基线失配为 409 account_conflict，最后管理员保护为 409 last_admin。审计按 ID 降序，每次最多 50 条，before 指定上页末条 ID，时间为 Unix 毫秒。
- 管理员 GET /api/settings 返回策略、基线、可写状态与倒序历史。POST 携带 revision 和 confirmed，均传 policy，恢复须匹配预览策略和原 revision，禁止覆盖，另传 restore、confirmVersion 和 password。冲突返回 409 settings_conflict，明确覆盖另传最新基线 overwrite。只读返回 409 settings_readonly，无法核实结果返回 503 settings_recovery，需[本机核对](development.md#面板设置与恢复)。
- GET /api/settings 的 access 包含 listen、trustedNetworks 和 trustedProxies，空数组表示默认。POST 改访问字段时传完整 access、confirmListen 和 password，恢复改用 confirmVersion 与 password 并匹配历史。status 为 pending 时返回 pending 对象，包含 id、seconds、access 和 policy。此时 GET 返回同一待确认对象并禁止继续编辑。管理员从新监听 POST /api/settings/confirm 提交 id，成功为 ok，路径、编号、期限或版本失配返回 409 settings_conflict。仍执行同源、CSRF 和会话检查。
- GET /api/monitor 供两种角色按需读取[实时概览](development.md#实时概览)，逐次只读核验会话，不延长空闲期限。points 按 Unix 毫秒升序，cpu 和 used 为百分比，load 为 1、5、15 分钟负载。uptime 为秒，memory 为 KiB。缺省字段表示未取得数值。
- MON-004 的 policy 包含 activeSeconds 和 idleSeconds。面板管理员 POST /api/monitor 提交 previous（编辑基线）和 policy（完整新值），基线变化返回 409 settings_conflict。采样策略为 L1，使用同源与 CSRF 校验，事务内复核角色、写策略和审计 sampling_change，提交后应用。迁移 005 在 qishu.db 新增单行 sampling_policy 表，未设置时使用默认值，读取错误阻止启动。
- MON-005、MON-006 扩展上述策略的 previous 和 policy，增加 retentionDays（1 至 365 的整数）和 historyDisabled（布尔值），沿用同一管理员事务和审计。GET /api/monitor 的 historyFailed 表示独立库打开或批处理失败。
- 两种角色可 GET /api/monitor/history?from=起点&to=终点。Unix 毫秒闭区间，起点非负，跨度大于零且最多 365 天。查询前后复核会话，不延长空闲期限。data 是按时间升序的已提交 points，每项增加 step（毫秒粒度）。空区间返回空数组，参数错误返回 400，历史不可用返回 503。
- sensors 中 state 为 ok、sleeping、unknown 或 failed。sleeping 仅指运行时电源挂起，盘片状态和磁盘温度均未知。at 为温度或挂起状态采样时间（Unix 毫秒），celsius 为摄氏度，alarm 标注达到驱动临界值。空数组表示无可用来源。
- points 中 network、disks 的 total 与 devices[].rates 均为 B/s 数对，分别按接收、发送和读取、写入排列。capacity 为字节。partial 标记不完整，failed 表示设备计数或身份读取失败，缺失速率不按零计。
- GET /api/environment 返回[环境快照](development.md#环境扫描)，scannedAt 为 Unix 毫秒，缺少 count 表示未知。POST 同路径由管理员提交，202 返回 data.id，并发重扫返回 409 scan_busy。发布前复核会话，完成记录与成功审计同事务写入。
- 管理员 GET /api/operations 按提交逆序查询最近 50 条扫描，before 传上一页末条 ID。POST /api/operations/{id}/cancel 请求停止，200 表示接受，404 表示记录不存在，409 cannot_cancel 表示已在取消或不再运行。见[后台操作](development.md#后台操作)。
- GET /api/events?topic=environment&topic=operations 建立 SSE，连接和版本变化时 data 仅为主题名。重连重新鉴权并按主题补取 REST 快照，离开页面后再进入时重新查询。只读用户仅允许 environment，混入未授权主题整体拒绝。每连接只保留两个版本号，按秒合并变化，15 秒心跳，单次写入限 3 秒。代理需关闭事件流缓冲。
- 每项操作传播 context，设置超时并关闭资源。HTTP 断开与取消独立长任务分别处理。结构化 slog 记录操作 ID、目标和结果，遵守脱敏规则。

## 系统与存储

优先原生接口，命令使用固定程序与分离参数，解析失败返回可识别错误。先读后写并验证实际状态，按资源串行化写操作。特权边界见[安全规范](security.md)。

internal/database 使用 SQLite 与 sqlc，见[数据库升级与恢复](database.md)。迁移按版本顺序执行，测试空库和旧库升级。参数化 SQL，跨表一致性用短事务。系统变更不能依赖数据库事务回滚。采集指标独立写入，监测写放大与磁盘占用。

## HOME-002 应用导航

登录后 GET /api/navigation 返回按组排序的 links 和本人 mode，不延长会话。POST 同路径沿用同源、CSRF 和会话校验。管理员 create 传 link，update 传 id 和完整 link，delete 传 id 和 confirmed=true。所有账户可用 favorite、unfavorite 操作指定 id，mode 操作传 internal 或 external。账户仅取自会话。目标不存在或收藏状态不匹配返回 404。变更与审计同事务，审计不记录链接内容。SQLite 迁移 004 添加公共链接、按账户关联的收藏和访问模式，删除账户或链接级联移除相关偏好或收藏。

## ALERT-001 通知中心

登录后 GET /api/notifications 返回本人可见的 items 和跨页 unread，二者在同一事务按发送时收件关系、当前角色和期限过滤。POST 同路径只传正整数 id，沿用同源和 CSRF 校验。重复标记已读仍成功，过期、不存在或无接收权限均返回 404。管理员 GET /api/deliveries 查询发送记录，只读账户返回 403。两种列表均按 ID 倒序，每页最多 50 条，before 为上一页末条 ID，createdAt 为 Unix 毫秒。GET 不续期，读取失败返回 503。通知中心分开刷新两种列表，不向 SSE 增加通知内容或计数。

业务模块调用 Notify 投递安全摘要，admin 仅投递给当前启用的管理员，all 仅用于非敏感状态。无收件账户时回滚。站内成功表示收件关系与发送记录已一并提交。外部渠道通过 RecordDelivery 记录 webhook 或 smtp 的 success、failed 或 suppressed。失败仅保存 timeout、rejected，其他原因统一为 unavailable。无公开投递接口，渠道和告警生产方另见 ALERT-002 至 ALERT-004。

合成验证通过 make check。TestNotificationAccess 和 TestNotificationRetention 覆盖双账户、重复已读、重建服务、降权、审计回滚、脱敏和到期毫秒边界。HTTP 测试覆盖越权、伪造账户参数和撤销会话。Notifications.test.ts 覆盖加载、已读刷新、空、拒绝、部分失败、语言切换和已读操作的焦点保持。

隔离桌面验收使用 Chromium 156（1366×768）、本地 HTTPS 测试服务、临时 SQLite 和合成通知。管理员与只读账户分别登录独立浏览器上下文，在中英和深浅主题四种组合下核对文案、表格背景和页面宽度。只读账户看不到管理员通知和发送记录，直接请求发送记录返回 403。Tab 定位后用 Enter 或空格标记已读，焦点留在操作格，刷新后本人计数保留，另一账户未读数不变。延迟写请求时按 Tab 移走焦点，刷新完成后未抢回。未覆盖其他浏览器或读屏软件，未向外部渠道发送通知。

## TASK-001 和 HOME-001

登录后 GET /api/tasks 查询[系统级计划任务](development.md#计划任务清单)，读取前后复核会话，不延长空闲时间。at 和 next 为 Unix 毫秒。items 按名称升序，upcoming 为同次读取的近期任务。partial 为 true 时空数组不证明没有任务。系统总线或两种枚举均不可用返回 503。

owner 取 managed、external、unknown。active 和 boot 保留 systemd 状态，另用 na、unknown、readFailed 表示不适用、未知、读取失败，活动状态 failed 表示单元失败。schedule 和 nextState 取 known、na、unknown、failed，分别限定 rules 和 next。无已知时间时省略 next。清单不含脚本，不提供任务事件主题。

管理员 POST /api/tasks/editor 使用同源 CSRF 和单帧 JSON（最多 256 KiB）。users 和 times 无结果时均返回空数组。open 获取普通用户名列表，空数组时允许显式选择 root，新建不预选 root，save 不接受空身份。open 指定 name 时还返回可编辑配置和 revision。preview 校验 calendar 或 boot 秒数，返回主机时区和最多五个原生时间字符串。save 要求 confirmed，创建时 revision 为空，编辑时必须回传读取基线。draft.retain 为每任务保留数（1 至 100，默认 20），只读 history 为逗号分隔的版本标识，按最近使用排序，每项为 r（曾以 root 使用）或 n 加 SHA-256 小写十六进制摘要。compare 传 name、revision 和顶层 version，返回 draft.script 供比较。save 带 version 时只恢复该脚本。涉及 root 另传 confirmName 和 password。cleanupPending 为真表示保存成功但需人工核对过期文件。响应前复核管理员会话。400 拒绝参数、计划、身份和引用，409 表示冲突或无法安全修改，503 表示不可用、已撤销、已恢复或结果未知。后者按 [恢复步骤](development.md#计划任务编辑) 核实，禁止自动重试。

同一接口的 previewImport 只传 draft.source 原定时器名，confirmed=false，其他草稿字段留空或零值。readOnly 给出不兼容原因，否则返回目标名、原计划、用户、脚本、引用路径和 revision。import 要求 confirmed=true，回传 source、name、user、revision。reference 留空复制，或传原路径引用，不接受提交脚本。预览与提交均不接受非零超时、重试参数或成功依赖。候选名已有上游或无法完整核对时预览返回 readOnly=target，提交返回 editor_conflict。root 要求新定时器全名和密码。清单可选 source 仅标识来源，按同次清单的原定时器活动和开机状态提示重复风险。见[任务导入](development.md#任务导入)。

导入切换失败仍返回 HTTP 503。editor_restored 审计为 failed，editor_unknown 审计为 unknown。可选 error.report 仅包含 OpenAPI 枚举。stage 表示首个未确认的切换步骤，可能在执行前已取消。recovery 表示首个未确认的恢复步骤，后续步骤未执行，restored 表示恢复核验通过。original 和 target 分别给出恢复尝试后 systemd 报告的活动及开机状态，缺失项为 unknown。断线无报告时不得从清单缓存推断切换进度。

同一接口的 inspect 只传 draft.name，其余草稿字段留空或零值。返回 control 的 enabled、running、invocation、dependencies、user 和 draft.revision。enable、disable、run、stop、delete 必须回传 name、revision 及 confirmed=true，禁止夹带脚本、版本或身份。实际运行用户为 root 时，run 和 enable 另传 confirmName 及 password。编辑和恢复沿用原调度启停状态，启停变化使旧编辑基线失效。成功后重新读取状态，删除后刷新清单。

## ALERT-002 外部通知渠道

管理员在通知中心管理实例。GET /api/channels 只返回 id、kind 和 enabled。POST 沿用同源与 CSRF 校验。create 指定 kind，默认停用。webhook 填完整 HTTPS endpoint，可选 secret 作为 Bearer 令牌，向目标 POST 含 text 的 JSON。smtp 填主机名 endpoint、单个发件地址 sender 和收件地址 recipient，username 和 secret 同时提供时使用 TLS 内的 PLAIN 认证。修改配置时新建、试发、切换启停后删除旧实例。实例编号不复用。

enable、disable、delete 和 test 只传 action、id 和 confirmed=true。试发允许停用实例，固定内容为 Qishu test。收到 HTTP 2xx 或 SMTP 在 DATA 结束后确认接收才算 success，不保证最终进入邮箱。非 2xx 或 SMTP 否定回复为 failed/rejected，超时为 failed/timeout，其他失败为 failed/unavailable。协议结果在 HTTP 200 的 data 内，按 id 对应。GET /api/deliveries 以 instance 标识实例，试发附 test=true。服务中断或记录失败时可能已发出，请先核对记录与收件端再决定是否重试。

仅 native 可外联。mock 的试发和常规投递均不解析地址、不拨号，逐实例返回并记录 suppressed/unavailable（模拟模式未发送），试发的 channel_result 同样为 suppressed。

内部 SendEnabled 逐个复核已启用实例，独立投递可对外发送的安全摘要并返回各自结果。停用或删除不撤回已经开始的发送。站内 Notify 不自动外发，告警生产和级别路由属于 ALERT-003、ALERT-004。

### 隔离验收

基线 e3e73c5。TestChannelMock 检查两种渠道的试发和常规投递均未拨号、未报成功并保留记录。TestChannelDelivery 将拨号限定在回环 TLS 收件端，分别创建三个 Webhook 和三个 SMTP 实例，核对认证、定向收件、拒绝和超时。停用两个后常规投递四条，两条成功、两条拒绝。核对十条记录的实例与试发标记、删除后历史及查询和审计脱敏。TestChannelBoundary 检查地址限制，TestChannelRevokedDuringTrial 检查发送中撤销会话。HTTP 测试覆盖只读拒绝、失效会话、确认与配置回显。组件测试覆盖部分失败、无权限和清除旧数据。

返修前（20b41dc）普通账户以临时状态目录运行 mock 嵌入构建。Chromium 1280 × 720 下交叉切换中文、英文与深浅主题，使用 Enter 新增、Tab 移动、空格打开试发和 Escape 取消，四组均通过且无横向溢出。本轮新增的未发送提示通过组件测试核对，未重跑浏览器验收。未接触真实收件人，未验证公网服务商兼容性。

本次 `make check` 通过，包括 Go 全包、3 项 Python 测试、前端测试及嵌入构建。`go test -race -count=1 ./internal/modules/auth -run Channel` 通过。

## TASK-006、TASK-007 执行历史与日志

两种角色均可 GET /api/tasks/history?timer=定时器名。返回目标服务最近 500 次可核实执行，按已知起止时间中的较晚者降序。id 为 systemd 执行 ID，start、end 为 Unix 毫秒，二者齐全且有序时相减得到耗时。exit 仅在正常退出且有证据时返回。result 为 success、failed、stopped、unknown。partial 表示数据源异常、记录不完整或超出展示范围。读取失败或不完整且保留期内没有可用摘要时返回 503。有可用摘要时返回 200 并标记 partial。只有完整读取且无记录时返回空列表。

管理员 GET /api/tasks/logs?timer=定时器名&id=执行ID，返回最近 200 条脱敏输出，lines 包含 at（Unix 毫秒）和 text。state 为 available、missing 或 expired。只有先前查到输出、本次成功查询为空时才报告过期。两接口均在每次查询前后只读核验会话，不延长空闲期。参数错误返回 400，未登录或已撤权返回 401，只读用户读取日志返回 403，执行不匹配或超出保留期返回 404，日志读取中断返回 503。

## ALERT-003、ALERT-004 告警策略

管理员在通知中心通过 GET /api/alerts 取得策略，POST 同路径提交完整策略，沿用同源、CSRF 和管理员事务校验。revision 不匹配返回 409 settings_conflict。修改同时审计 alert_change，目标为 alerts。只读用户不能读写策略、查看发送记录或接收这些管理员通知。无新增 Helper 权限、事件主题或任意消息入口。

规则默认停用。cpu、memory 按百分比（大于 0 且不超过 100）、load 按一分钟负载（大于 0 且不超过 1000000）、temperature 按已有 CPU 传感器摄氏度（大于 0 且不超过 300）评估。达到 threshold 起计时，seconds 为 0 至 86400 的整数。collection、task、smart 的两项数值均为 0。只订阅监控实际样本，不增加采样或访问磁盘。磁盘总字节数不能证明空间使用率，休眠状态不能证明盘温，两者均未接入阈值。

样本年龄不能超过本次采样周期。序号不连续、时间倒退、间隔超过本次周期加一秒或缺失有效值均打断计时。重启从零计时。已触发的异常在缺口期间保留，只有新鲜正常值能解除。recovery 默认开启，控制资源、采集与 SMART 恢复通知。采集错误按来源识别，未知状态不证明恢复。持续异常只记录首次重复抑制，解除后可再次触发。调整路由不清空异常。

任务归档在启动及每五分钟核对后汇总自启用起、保留期内有明确失败结束证据的执行。按服务和执行 ID 去重，摘要含总数和前八项服务名。共享服务的多个定时器不能证明触发来源。停止、未知和缺失记录不推断结果。迁移 010 增加 alert_policy、alert_runs 和 alert_details，执行去重随任务摘要删除，发送详情随发送记录删除。执行去重、站内收件、抑制原因和每个外发实例的待发记录同事务提交。资源评估在同一事务读取策略并保存同一样本的全部事件，提交后才推进内存状态。写入失败时在样本有效期内重试，持续不可用时保留上次确认状态，过期样本不能补作恢复证据。

Web 独立协程启动时及每两秒处理待发记录。alert_details.phase 非空时优先作为发送记录的 result 返回。pending 表示未开始，领取时复核启用状态并先提交 unknown，再释放数据库连接进行网络调用。完成后同事务清除 phase 并保存实际结果。中断或结果写入失败保留 unknown，需人工核对接收端，重启仅继续 pending。停用或删除同时将未领取记录转为 suppressed/disabled，再启用也不补发。已领取的发送无法撤回。mock 直接记 suppressed/unavailable。发送时间字段为记录创建时间，记录随通知保留期清理。

info、warning、critical 各至少选择站内、Webhook、邮件之一。外发使用所选类型全部启用实例，沿用 ALERT-002 的网络和 mock 边界。start、end 均为空时关闭免打扰，否则为主机本地 HH:mm，含起点不含终点，可跨午夜。bypass 仅允许严重级别突破。发送记录的 summary 标识异常，suppression 为 quiet、repeat 或 disabled，分别表示免打扰、重复、没有启用实例。受限消息不补投。

### ZFS-006 SMART 告警

通知中心的 smart 规则默认关闭，旧策略读取时补入关闭的规则。仅在管理员确认单次检测且 Helper 复核设备成功后，消费本次返回的 SMART 结论。告警不发起探测，不使用清单、概览或订阅的历史读数。只接受时间处于本次请求范围内且晚于该盘上次有效结论的 bad 或 good。休眠、未知、仅有温度、读取失败及 Helper 离线均不解除异常。

按稳定指纹区分磁盘，改名延续状态，同名换盘独立评估。首次异常按级别路由，连续异常仅记录首次重复抑制。新的正常结论解除异常，按 recovery 决定是否通知。摘要只含级别、SMART、检测时的设备名及双语结论。alert_policy 内部按指纹保存最后有效时间、异常和重复抑制状态，与收件和发送记录同事务提交，不改变策略版本，不通过策略接口返回。重启保留，停用规则清空。入队或状态保存失败时回滚并记录错误，等待下次有效检测，不重新探盘。

合成 SQLite 回归核对旧策略、异常及重复、过期与乱序、休眠与读取失败、同名换盘、改名恢复、免打扰、渠道停用、关闭恢复及事务回滚。Chromium 156（1366×768）独立加载策略组件，以合成接口核对中英、深浅主题、Tab 与空格启用、Enter 保存和重新加载返回 403 后清除表单。未串联实机检测、真实渠道或完整会话降权流程。

### 告警隔离验证

基线 345fdca。TestAlertContinuity、TestAlertSources、TestCollectionRequiresEvidence 和 TestAlertSamples 覆盖临界值、短暂越界、缺口、过期、恢复、复发、采集错误、多传感器和队列溢出。TestAlertReconcile 使用临时 SQLite、TASK-006 归档和合成执行证据，跨午夜启用严重突破，重建服务三次，两项失败仅汇总一次，站内一条、回环 TLS Webhook 一次，未选 SMTP 无拨号。核对 mock、重复及免打扰的抑制记录。HTTP 和组件测试覆盖只读、失效会话、加载、权限撤销和部分失败。

普通账户运行嵌入式 mock，临时状态目录，Chromium 1280 × 720 下中文、英文与深浅主题四组均用空格切换、Tab 移至级别、Enter 保存，刷新核对规则与页面宽度。本轮未重跑浏览器。

首轮返修基线 3666f5a。TestAlertCrashBoundary 验证仅外发、第二个实例写入失败整体回滚、领取中断、停用再启用、删除及重启仅尝试未开始实例。TestAlertEvaluationRollback 在异常与恢复各自第二项注入写入失败，重试后每项仅成功一次。TestAlertReconcile 中三个定时器共享和独立执行合计两项失败。

按[一次性来宾方法](development.md#隔离验收方法)使用无网卡 Debian 13.8、systemd 257.13、仓库双服务及合成站内策略。确认双服务 active 后停止并核实均 inactive。启动 sample.timer，普通账户脚本退出 7，journald 确认 failed，站内通知为零。连续三轮先启动 Helper 再启动 Web，逐轮查询后停止双服务。三轮均为同一 invocation、退出码 7、一个去重条目、一条管理员失败汇总及一条站内成功记录。策略由停服时写入合成库提供，未串联浏览器、物理磁盘、真实渠道或整机断电。

返修后 make check（含 OpenAPI 类型一致性和 39 项前端测试）、auth、tasks、monitor、database、httpapi、app 六包 go test -race 及 git diff --check 通过。

计划任务编辑帧的 draft 可选 timeout（每次尝试秒数，0 至 86400）、retries（0 至 10）、interval（秒，有重试时 1 至 86400）、success（一个同身份下游定时器全名）。零值或空字符串保持旧模板。保存失败 editor_policy 表示策略或依赖校验未通过。inspect 的 control.upstream 和 control.downstream 表示直接上下游，无关联时省略。control.upstreamIncomplete 为真时只列已核实的上游，不能据此推断无关联。关联未解除或上游核对不完整时删除返回 editor_conflict。详见[重试与成功依赖](development.md#计划任务重试与成功依赖)。

## DISK-001 物理磁盘清单

登录后打开 `/disks`，两种角色均可 GET `/api/disks`。只接受无参数查询，读取前后复核会话和所需角色，不延长空闲时间。Web 以普通账户按需读取，无 Helper 调用、写操作、探测命令、块设备打开或磁盘事件主题。沿用现有 SSE 的会话撤销检查，断流时页面隐藏管理员标识。刷新失败隐藏原清单，重试重新取样，不保存清单或授予操作权限。

- mode 为 native 或 mock。native 枚举 `/sys/block`，以 sd、vd、xvd、NVMe 命名空间和 MMC 用户区整盘为根。此范围按内核呈现的设备区分，不拆解硬件阵列、虚拟机后端或跨路径推算物理盘数量。capacity 为内核扇区数乘 512 的字节数，缺失表示未知。只展示根容量。online 表示有容量且设备未报告不可用，offline 表示无介质容量或驱动报告不可用，unknown 表示证据不足。状态不代表盘片转动、健康或可安全写入。
- nodes 从整盘沿分区目录与 holders 遍历，targets 是直接上层设备名。共享节点在每个相关根下各列一次。按设备号关联 Web 挂载命名空间的 `/proc/self/mountinfo`。mounts 只返回可核实的挂载编号，空数组显示“未匹配到直接挂载”，省略表示未知。没有匹配不能证明设备未挂载，多设备文件系统和其他挂载命名空间可能没有对应记录。无法由设备号直接关联的文件系统不推断成员。局部失败返回 partial，保留可核实关系，不能据此认定没有设备或占用。枚举失败返回 503。
- 管理员专有 identity 为 known、missing、conflict 或 changed。只在取得唯一的驱动缓存 WWID 或 MMC CID 时返回 SHA-256 摘要 fingerprint，不返回原值、序列号、路径或日志。未提供可用标识时不回退到设备名。读取前后复核 diskseq 和设备号，设备消失、实例变化或无法核实实例时舍弃受影响的关系，根标记 changed。摘要仅用于人工比对，同名换盘不得继承任何授权。刷新先按摘要核对重命名。同名设备前后缺少可比摘要或存在标识冲突时，管理员看到身份无法核实提示。清单不完整时也不据缺项判定设备消失。

### 合成验收

Go 合成文件系统覆盖整盘与分区、共享多层映射、容量、挂载记录不完整、空与失败、重命名、同名换盘、标识缺失与冲突、读取中实例变化，并分别记录两种角色的采集路径。管理员额外读取仅限合成 SCSI、NVMe 和 MMC 的缓存标识属性，虚拟盘无标识时不另行探测。HTTP 测试覆盖角色脱敏、伪造参数、写请求拒绝、撤销会话和管理员降权后 SSE 关闭。组件测试覆盖中英文切换、深色类下展开、51 盘分页、加载、空、局部失败、拒绝、直接挂载无匹配、同名设备标识缺失、冲突与恢复和旧标识清除。无可取消的写操作。

首轮修复后 `make check` 通过。无头 Chromium 156 在 1280 × 720 下加载构建产物，拦截全部请求，仅提供本地静态文件、合成会话和 51 盘清单。管理员与只读用户分别切换中英和深浅主题，8 组均确认表头背景随主题变化、无页面横向溢出、Tab 从刷新按钮移至首盘时焦点可见、Enter 展开、空格收起后保留焦点、直接挂载无匹配文案和摘要权限正确。两种角色均用 Enter 翻到第二页。模拟事件流断开及降权，旧摘要清除，重新核验会话后只读页面无摘要。

浏览器使用模拟事件源，真实 SSE 的撤权行为由 Go HTTP 测试单独覆盖。待隔离 Debian 13 核对实际驱动属性、热插拔、多层挂载、Helper 停止时读取和休眠盘未被唤醒。未完成实机验收前保留未勾选。

## ZFS-001 已导入池

两种角色按需访问 `GET /api/zfs/pools`，不接受查询参数，不续期，读取前后核验会话。共用脱敏结果，无独立 SSE 主题。只返回池名、状态、容量、已分配字节、拓扑位置、类型、错误计数和可核实的物理盘内核名。节点名、原始路径、GUID、设备标识和诊断原文均不转发。

native 在普通 Web 账户下检查工具、内核模块和控制设备是否存在。缺少时返回 available 为 false。固定调用 `/usr/sbin/zpool status -j -p -P`，按 OpenZFS 2.3 JSON 读取，串行、限时 5 秒、输出上限 8 MiB。成功且 pools 为空才显示无池。权限不足、不支持 JSON、超时或解析失败返回 503。无需 Helper，不扫描未导入池，不读取设备内容或请求电源检测。

按原生输出顺序保留数据、日志、特殊分配、去重、缓存和热备分支。位置仅代表当前快照，不作为操作标识。容量及已分配值取根统计。在线根有总容量且省略零分配字段时显示零，其他缺失统计显示未知。仅为在线磁盘叶节点按 devid 核对系统 by-id 链接，仅匹配 DISK-001 中身份可核实的在线整盘及其直接分区。共享逻辑设备下的分区或归属冲突的节点不关联。链接变化、缺失或无法核对时保留节点，不按历史路径或设备名猜测。

### ZFS-001 合成验收

`make check` 通过。Go 覆盖空池、异常输出、正常及降级根、镜像顺序、缺失成员、热备、链接变化、多盘共享 md 与 dm 分区、直接分区归属冲突、同名路径拒绝关联、错误计数与脱敏。HTTP 覆盖两种角色、拒绝附加参数和写请求、未授权查询与无效订阅。组件覆盖加载、101 行拓扑、无权限、空池、能力缺失、失败后隐藏旧数据。无写入或确认操作。

无头 Chromium 拦截全部请求，用构建产物和合成会话、池响应，在 1280 × 720 核对两种角色、中英、深浅主题共 8 组。验证 Tab 从刷新移到池摘要、焦点可见、Enter 展开、空格收起、101 行显示及页面无横向溢出。浏览器禁用事件源，真实 SSE 撤权由既有 HTTP 测试覆盖。

### ZFS-001 隔离来宾验收

Debian 13.8 KVM 使用已有 OpenZFS 2.4.5 内核模块，在来宾临时目录解包 Debian 2.3.9 工具与库。普通 qishu 账户读取 2.3.9 的正常与降级快照，另核对系统 2.4.5 工具的降级快照。未替换系统软件。使用临时稀疏文件建池，关闭挂载和缓存文件写入。导出后移走一个镜像成员，在原路径新建同名空文件，仅从测试目录按池 GUID 重新导入。测试后核对 GUID、导出池、确认无池并清理临时目录。

2.3.9 无池输出为 `pools: {}`。有池时 `vdevs` 下以池名为键的根节点包含数据镜像，池级另列 logs、special、dedup、l2cache、spares。叶节点省略 vdevs，未见空子对象。来宾临时 Go 测试用本模块解析三份原生快照，每份保留 13 个节点，核对容量、已分配量字段及路径脱敏。降级时池与镜像为 DEGRADED，原成员在 data.0.0.0 为 CANT_OPEN，未关联同名替代文件。

文件成员无法验证真实块设备 by-id 关联及物理盘同名替换。尚未验证 2.3 内核模块、Helper 停止时的读取和物理盘休眠，保留未勾选。

## DISK-002 与 MON-004 磁盘健康

清单与概览传感器的 health 共用电源及历史读数格式。powerAt 与 last.at 均为 Unix 毫秒，分别对应运行时电源采样和上次成功读取 SMART 的时间。active、suspended 只描述运行时电源，不能证明盘片是否旋转。缺少来源为 unknown，采集错误或实例变化为 failed。standby 仅供确证的休眠状态使用，当前无可安全证明盘片停转的来源。保留概览的查看与空闲周期。清单按请求读取内核缓存，不启动额外后台探测。历史读数仅存在 Web 内存，按名称和 diskseq 隔离。名称或实例变化、服务重启后不推测旧值。缺少温度不按零显示，历史读数不进入实时温度告警。

管理员向 `POST /api/disks/check` 提交 name、fingerprint 预览。ready 返回一分钟有效的单次 ticket。确认时提交原目标、ticket 和 confirmed=true，取消不发送执行请求。changed 表示授权、目标或依赖已变化，刷新清单并重新预览。missing 表示缺少 smartctl，unsupported 表示设备不支持，unavailable 表示特权能力不可用，failed 表示读取失败。ok 只表示读取完成，重新查询清单核对 good、bad 或 unknown 和时间。断线或 unknown 时核对该盘、历史读数时间与审计，不自动重放。

预览与确认都可传 test，取 short 或 long。省略时只读健康、温度和设备自检报告。busy 表示已有自检，未启动新测试。started 仅表示启动命令返回且复读观察到自检运行，审计成功只覆盖启动。确认后未观察到运行、命令超时或目标无法复核时结果未知，不能将此前成功记录归给本次请求。

health.last.test 展示设备当前自检或最近一条日志。kind 为 short、long 或 unknown，state 为 running、passed、failed、unsupported 或 unknown。progress 为可选完成百分比，ATA 运行时按剩余比例折算，不从历史日志猜测当前类型。中断、空日志或证据冲突时不判通过。重新打开页面仍只读缓存，管理员使用手动检测 SMART 确认后读取最新报告。设备独立运行，面板不轮询、停止或重放自检。日志可能来自其他工具，无法证明对应某次提交。

smartctl 报告部分命令失败时返回 failed，保留可核实的温度、健康异常、运行进度或明确的不支持状态。此时不确认健康正常，不采信旧日志的通过结论，也不启动测试。仅有 NVMe 运行字段缺失不能判为不支持，读取得到的健康及温度仍可展示，启动请求返回 unknown。启动前目标或工具复核失败返回 changed。

## DISK-003 文件系统挂载

管理员在原生模式的磁盘页按需查询。POST /api/mounts 使用同源、CSRF 和管理员会话校验。list 返回当前挂载 current 和独立的开机配置 boot、target。外部记录只表示发现配置，包括 noauto 等未知选项，不推断重启一定挂载。只读账户继续使用 DISK-001 的脱敏关系。Helper 离线时 Web 尝试从 sysfs、udev 缓存和 mountinfo 提供只读结果，开机归属未知。

mount、unmount、enable、disable 分别预览单项变更。L2 确认提交同一动作、设备名、路径、version 和 confirmed。预览摘要包含物理盘标识、设备实例、文件系统、适用时的目录身份、挂载表、交换区和 fstab。Helper 重新采集并检查 systemd 依赖，挂载或启用开机配置前另以 blkid 核对实际介质，可能唤醒磁盘。409 表示不安全或预览失效，503 表示不可用、操作失败或结果未知。error.mounts 可包含复查结果。断线后刷新核对两个状态，不自动重试。

仅支持直接物理盘或分区。需唯一稳定标识、文件系统 UUID 和可核实的系统盘范围。系统根在映射设备、ZFS 或多设备布局等无法确认时保持只读。允许 /mnt 或 /srv 内嵌套目录，各段限 ASCII 字母、数字、连字符和下划线。按 systemd 路径规则转义后单元名不超过 255 字节。拒绝祖先和后代挂载冲突。临时挂载不改启动配置，普通卸载不强制、不分离。启用前先卸载，确认底层目录为空。引导时通过 systemd 条件再次检查目录存在、非符号链接且为空。取消时只核对设备及配置归属，原目录消失或新增文件不妨碍取消，绝不删除目录内容。开机操作只改下一次引导配置，不触发全局重新加载。重启后须重新查询核对实际挂载。

### DISK-003 验证记录

`make check`（含 56 项前端测试）和 `git diff --check` 通过。合成测试覆盖 EXT4、XFS 的预览摘要变化、系统盘与未知根保护、路径拒绝、外部配置、依赖缺失、占用与部分失败结果判定。HTTP 覆盖只读直接请求、未知字段和缺失确认版本。组件覆盖中英文、取消无提交及冲突后展示外部配置。模拟结果不证明内核挂载或开机生效。

第一轮返修补测共享 md/dm 分区拒绝、重复设备号、嵌套挂载与转义、Helper 帧超长、混合动作、过期、额外字段及缺少预览。使用单独 KVM Debian 13 云镜像快照和两块 512 MiB 可丢弃 SCSI 盘，来宾内由 qishu 账户经 Unix 套接字调用服务单元运行的 Helper。未连接宿主块设备。验证结果如下。

- EXT4、XFS 在嵌套目录临时挂载，开机配置未增加。占用时普通卸载失败且仍挂载，释放后卸载成功。已挂载时启用配置、通过父目录符号链接挂载及选择系统分区均拒绝。
- 两盘启用后重启，设备名互换，依据 UUID 核对挂载点及合成文件均正确。再次卸载后在 XFS 的底层目录写入文件，第二次重启只挂载 EXT4，底层文件仍可读。非空和已删除的目录均可取消配置。
- 分别修改两类文件系统的单元后拒绝取消并保留编辑。核对 XFS 挂载点原 ACL 不变。将启用链接目录临时覆盖为只读，分别使两类单元发布后链接创建失败，均返回 unknown，残留单元显示为外部配置。停用 Helper 后套接字客户端返回 unavailable。
- 无头 Chromium 在 1280 × 720 下拦截所有网络请求，使用构建产物和合成响应。中英、深浅、管理员与只读共八组，核对入口权限、主题及无横向溢出。管理员以 Enter 加载、空格预览并取消，确认未提交，检查 75 条列表、加载、空状态及 403。

集成 DISK-002 与 ZFS-001 后，以合成 sysfs 验证清单采集后同名换盘及 diskseq 消失时，旧盘和分区均不得继续操作。使用 Go 虚拟时钟模拟不可取消的慢挂载，核对超时返回 unknown、未退出前拒绝新挂载及 SMART、过期请求不启动、原工作退出后恢复受理。最终 `make check`（含 58 项前端测试）、`git diff --check` 及 Helper 和 disks 包的竞态检查通过。

上述来宾与桌面记录来自第一轮返修。最终集成未重新注入真实内核阻塞，未联合验证真实 Web 会话经过 Helper 的整条链路、断线恢复及真实桌面权限切换。保留未勾选。

## ZFS-002 数据集树

两种角色按需访问 `GET /api/zfs/datasets`。不接受参数，不续期，读取前后核验会话和所需角色。只有管理员收到 mountpoint。没有数据集订阅，沿用会话事件撤权与缓存清理，事件连接断开时隐藏挂载点。仅普通 Web 账户读取，不依赖 Helper，不写数据库或修改池配置。

native 先取 ZFS-001 已导入池清单。数据集元数据可能需要磁盘 I/O，不能用运行时电源 active 判断盘片状态。按池内位置逐个核对父子关系和同级序号。数据根必须非空，mirror、raidz、draid 分支至少有两个直接子节点，磁盘只能作为叶节点。仅对磁盘均已关联、整盘 sysfs 的 queue/rotational 均为 0 的受支持拓扑继续读取。旋转盘、文件成员、未关联成员和无法核实的拓扑列入 skipped，页面提示跳过。此策略依赖内核报告与清单时点的关联，无法排除底层虚拟化误报、外部并发换盘或池替换。没有定时刷新、设备探测或唤醒操作。

按池固定调用 `/usr/sbin/zfs get -j -p -t filesystem,volume -r <字段列表> <池名>`，仅请求白名单字段，递归目标来自已核实池名。串行查询限时共 6 秒，每池输出上限 8 MiB。缺少工具或内核支持返回 available 为 false。局部失败标记 partial，保留可解析的节点，缺失空间不计零。查询失败且无可用节点返回 503。仅成功读取且无池时展示空状态。重新刷新读取现状，不重放任何操作。

items 按名称分量排序，以完整数据集名表示层级。used、available、referenced 均为字节。父级使用量包含后代。有效属性值保留原生精确字符串，容量属性按字节展示。仅原生来源为 INHERITED 且来源指向本次可核实的祖先文件系统时返回 from，来源不明标为 unknown，不比较父子值推断。

### ZFS-002 验收记录

`make check` 通过。合成测试覆盖多层继承、本地覆盖、默认值、无效来源、缺项、损坏节点、零值、挂载点脱敏及旋转盘跳过。补测非旋转盘旁的空分支、单成员分支、缺失父节点、位置重复、序号断档与磁盘下出现子节点，均跳过整个池。HTTP 覆盖两种角色、无效订阅、拒绝附加参数和写请求、读取期间撤销会话。组件覆盖加载、空、能力缺失、失败、无权限与角色变化。

桌面浏览器使用本次构建及合成会话和响应，在 1280 × 800 核对中文浅色管理员和英文深色只读用户。101 行无页面横向溢出，刷新按钮后 Tab 到摘要，Enter 展开、空格收起。只读页面隐藏合成响应中的挂载点，管理员模拟事件断线后也隐藏。无写操作或确认流程。

隔离 Debian 13.8 KVM、OpenZFS 2.4.5，使用临时文件池，禁用挂载、缓存文件与卷设备。普通 qishu 账户读取根、三层文件系统及 8 MiB ZVOL，父级 compression 从 lz4 改为 gzip 前后的原生 JSON 经本模块解析，继承值更新、本地 off 保持，卷容量与角色过滤符合预期。另在来宾用普通账户运行实际读取入口，确认文件池被跳过。测试池按 GUID 复核后导出并清理。本次文件池的原生快照单独采集。

集成基线 8e72b13，重新通过 `make check`。使用独立无网卡 QEMU TCG 来宾，Debian 13.8、内核 6.12.121、OpenZFS 工具及模块均为 2.3.9。仅接入一次性 384 MiB 虚拟 SCSI 盘，关闭挂载、池缓存文件和卷设备。普通 qishu 账户在固定环境下分别将 `-r` 放在白名单字段前后，两个查询均成功，JSON 逐字节相同。实现将选项统一置于字段前。

非旋转盘场景中，池成员通过 by-id 关联到整盘。来宾未启动 Helper，普通账户用临时 Go 测试入口经真实登录会话、HTTP 路由和原生读取器查询。管理员和只读用户均收到五个节点及空间统计，仅管理员收到挂载点。父级压缩由 lz4 改为 gzip 前后分别核实继承值、来源、本地 off 和 8 MiB 卷容量。另一次启动将虚拟盘标为旋转盘，确认成员关联正常后，以记录调用的替身检查 zfs 命令，两种角色均跳过该池，未启动命令。两次均已导出池并关闭来宾。虚拟盘不能证明物理盘实际休眠，未验证运行中停止 Helper 的切换，保留未勾选。

## ZFS-005 Scrub 巡检

池页复用 GET `/api/zfs/pools`。原生模式的 scan 展示最近一次扫描类型、状态、起止时间（Unix 秒）、已扫描和预计字节数及错误计数。空记录、未知状态、取消和暂停分别展示。刷新、重新打开或服务重启均以当前池报告为准。只读用户可查看扫描，管理员可按需查询历史和调度。Helper 离线仍可查看普通账户取得的池报告。mock 不提供执行入口。

管理员沿用 POST `/api/tasks/editor`、同源 CSRF、会话复核与串行 Helper。pool 仅为已导入池名。列表和刷新不查调度属性或历史。每次查询历史或预览前，界面先说明指定池可能产生介质读取并唤醒磁盘，取消不发请求。四种巡检动作均须显式提交 allowWake=true，写入确认也涵盖本次重新读取。Web 与 Helper 分别检查，Helper 在调用 zfs get 和 zpool history 前核对池扫描摘要。inspectScrub 和 previewScrub 提交 confirmed=false、draft.revision 为池扫描摘要，其他草稿字段为空或零。前者返回最近最多 20 条匹配该池的 `zpool scrub` 命令时间（UTC），缺失、超限或不可读时提示无可核实历史。历史不能证明完成。scrub.next 为已知下一次 systemd 调度（Unix 毫秒），省略表示未知。后者可传 draft.calendar 预览主机日历。写入须 confirmed=true 并回传预览 revision。摘要绑定池 GUID、配置代次、扫描、调度与预览时间。状态冲突返回 409，刷新后重新核对。

- startScrub 按 L2 说明全池读取、唤醒和负载，允许系统所在池。Helper 只执行固定的单池巡检，复读同一 GUID 的新扫描开始证据。成功只表示已启动。扫描、暂停、重建、目标不明或身份变化拒绝启动。
- scheduleScrub 按 L3 逐次核对完整池名 confirmName、当前密码、日历及预览。Helper 从 GUID 派生任务名，固定生成 root 脚本，拒绝客户端传入脚本、用户或引用。按既有任务发布、启停、版本和恢复流程管理。依赖 systemd、Python 3、OpenZFS JSON 工具。停用或卸载面板保留任务。运行时检查 GUID、扫描和外部计划，冲突退出，不恢复暂停的扫描。任务成功只证明启动命令返回成功。
- 核对 Debian 的 zfsutils-linux 巡检配置和池属性 org.debian:periodic-scrub、ZFS 实例定时器及名称含 scrub 的潜在冲突。模板和 e2scrub_all 排除。qishu-scrub_ 前缀不能证明归属。Helper 和独立脚本核对 GUID 派生名、实际加载的双单元和脚本内容，只有可核实的其他池巡检免于冲突。独立脚本还将运行中的脚本凭据与自身单元匹配。旧模板或外部改写无法核实时保留原任务并提示冲突。未知归属不接管，外部冲突阻止新建并提示手动核对。不能从任意名称的自定义包装脚本、其他用户的调度或外部主机推断所有巡检。避免主机侧并发改名、导出或变更计划，原生命令按池名寻址，复核与调用之间无跨进程事务。
- 沿用 pending 与结果审计，动作 startScrub、scheduleScrub，目标为池名。超时或证据不足显示结果未知，核对该池报告、历史和任务清单。禁止自动重放。原始历史、设备路径及密码不进入审计。

### ZFS-005 验收记录

首次实现基于 98d78d4。隔离 Debian 13 KVM 使用独立来宾盘、OpenZFS 2.3.9 和临时文件池。经原生 HTTPS、普通 Web 账户和 root Helper 发起手动巡检，核对历史、完成时间及零错误。识别 Debian 默认外部调度后，仅在测试池显式设置周期巡检属性为 disable。新建单次日历任务，核对下次时间并停止 Web 和 Helper。到点 systemd 独立执行一次，双服务恢复后查询得到两条历史，最近完成时间与池报告一致。另启用外部月度实例后触发受管服务，服务拒绝执行，历史未增加，外部实例仍活动，原配置摘要未变。暂停扫描后预览和直接启动均返回 409，池仍暂停。首次实现的构建在第二个池复验独立调度，预览后新增外部定时器使旧确认返回 409，扫描时间未变。审计核对手动启动、创建调度及冲突的意图和结果。两池已导出，专用来宾已关机清理。

`make check` 通过。合成回归覆盖扫描状态、缺失记录、同名换池、重建、错误计数、历史过滤、参数夹带、越权、确认取消和降权。无头 Chromium 1280 × 720 使用合成会话和 101 行拓扑，覆盖中英、深浅主题、两种角色、键盘展开与取消、无页面横向溢出。未实测系统根池、真实介质错误、重建并发与物理休眠。

第一轮修复集成至 142bc1b7，`make check` 通过。TestScrubIndependentGuard 使用任务模块实际渲染的双单元与脚本，替换系统查询和最终执行，核对本任务缺失、同前缀外部单元、伪造派生名、脚本变更、合法跨池任务以及错误巡检状态。Go 和独立脚本均允许未报告附加巡检及明确的 NONE、FINISHED、CANCELED，拒绝进行中、显式空值及未知值。HTTP 与 Helper 回归验证未同意读取时拒绝。组件测试核对三个读取入口取消后没有网络请求。合成桌面复测两种角色、中英、深浅主题共八组，管理员键盘取消三种读取均未发出巡检请求，单次允许后仅预览一次，取消写入后返回原入口。此轮未在真实 systemd 来宾重新验证新版脚本或测量物理唤醒。

### ZFS-005 最终集成复验

集成基线 7b34a44b。重新生成 OpenAPI 类型，`make check` 和 `go test -tags embedded ./...` 通过。无头 Chromium 在 1280 × 720 下以合成会话复测中英、深浅主题、两种角色共八组。核对池页三种读取入口键盘取消无巡检请求、允许一次后仅预览一次、取消写入、只读无操作入口，以及断流后隐藏巡检控件和数据集挂载点。只读页面即使收到合成挂载点也不展示。

独立 Debian 13.8 KVM 来宾使用 systemd 257.13、内核 6.12.121、OpenZFS 工具与模块 2.3.9。核对来宾程序与本轮构建摘要一致。两个一次性文件池均关闭挂载和池缓存，只在试验池上显式排除 Debian 周期巡检。通过原生 HTTPS 会话、Web 与 Helper 验证缺少本次读取同意时查询和预览均返回 400。分别创建月度计划与每 30 秒触发的试验计划，两个受管池互不误报。

首次到点前 18 秒停止 Web 和 Helper。真实 systemd 调用新版独立脚本，核实双单元加载属性、脚本凭据和池身份后，巡检开始时间与预告时间精确到秒一致。原生报告为 FINISHED、零错误，复启后面板核对历史仅一条，下次时间为 30 秒后。另建同前缀且符合派生名称格式的外部空操作定时器，确认冲突提示及旧预览提交返回 409。再次停双服务，下一次到点受管服务退出码为 1，两个池的巡检命令计数保持一和零。外部定时器仍活动，外部双单元及 Debian 周期配置摘要未变。停止试验定时器并复启面板，仍显示原完成时间、单条历史及外部冲突，审计可核对创建与拒绝结果。已导出两池、核对无池并关闭清理来宾。未覆盖物理休眠、系统根池及真实介质错误，保留未勾选。

## ZFS-003 数据集创建与属性编辑

系统持有 ZFS 配置。仅 native 管理员可在已导入池内创建文件系统子集或修改非根文件系统。L2 操作。POST `/api/zfs/properties` 使用同源、会话和 CSRF 校验。传 action（create、edit）、完整 name 及 values。创建不补父级，省略项使用系统默认或继承。编辑只传要改的项。quota、reservation 用十进制字节，0 清除，recordsize 为 512 到 131072 之间的二次幂。compression 允许 off、lz4、gzip、zstd，atime 和 readonly 允许 on、off，sync 允许 always、standard、disabled。除配额和预留外，单传一项 inherit 恢复继承。批量设置只执行一次原生命令。

预览列出目标、有效值、来源和受影响的后代。同名本地覆盖阻断传播，降低同步保障时提示风险。确认携带原请求、confirmed 和一次性 version。Helper 内存票据绑定会话摘要、请求、池 GUID、磁盘身份与实例、系统挂载、目录身份、全池文件系统及卷 GUID 和相关配置。两分钟过期，提交即消费。Web 复核管理员并记录 pending 与最终审计，Helper 校验套接字对端、独占设备操作槽、复核参数与原生状态。变化或过期返回 409，重新预览后再确认。Helper 不可用返回 503，保留原有独立只读查询。

- 沿用 ZFS-002 的非旋转盘门槛。仅支持直接 EXT4 或 XFS 根、能确认系统范围的在线池。拒绝系统盘成员、启动池、只读池、替代根、未完成接收、无法核实来源及受影响的共享、加密或卷依赖。活动交换和 fstab 交换项须能追溯到池成员以外的直接分区。核对分区设备号、所属整盘及实例序号，拒绝交换文件、映射设备、池成员及无法核实的来源。交换启停、优先级、容量、设备或配置变化使预览失效，已用量波动不影响确认。核对祖先文件系统数量限制、用量、配额与新增预留需求。可用量在确认时重新检查。
- 创建和设置挂载点使用 -u。本次不挂载、不卸载。涉及挂载点、访问时间或只读的受影响文件系统须未挂载。挂载点可用 none 或 /mnt、/srv 下现有的 root 安全空目录。检查当前挂载、fstab、挂载单元和池内路径，拒绝符号链接、目录替换及冲突。fstab 目标含重复斜杠、点段、转义、符号链接或无法逐段核验时拒绝设置，不跨入其他挂载探测。多个导入池时拒绝设置目录，避免探测其他池。恢复挂载点继承若可能自动挂载则拒绝。
- 执行后回读，按对象和属性比对有效值、来源及挂载状态。报告 ok、partial、failed 或 unknown。中断后从审计核对操作者及目标，刷新数据集树，逐项核查目标和后代。仅有 pending 或缺少可靠证据时结果未知，不重放或回滚。外部特权进程在检查和原生命令之间仍有竞争窗口，请勿并发维护。停用后保留系统配置和数据。

### ZFS-003 属性验收

独立无网卡 KVM，Debian 13.8、内核 6.12.121、OpenZFS 2.3.9。临时 512 MiB 非旋转虚拟 SCSI 盘，按稳定链接建池，禁用池缓存。来宾临时测试入口调用本模块，验证八项属性创建、子集继承、父级外部修改使确认失效、恢复继承、多项变更、挂载点设置与恢复，全程未挂载。过低配额、超量预留和非空目录均阻止提交。在执行入口注入仅写入压缩后返回错误，实际回读父子压缩均匹配、同步策略均未匹配，报告 partial。另用普通 qishu 账户、临时数据库、真实会话和 HTTP 处理器连接独立 root Helper。Helper 因来宾 /run 权限不安全拒绝启动时请求返回 503 且未创建目标。修正来宾权限后创建成功，核对原生属性、成功审计与重复确认被拒。按 GUID 核对后导出池。

1280 × 800 浏览器使用构建产物与合成响应。150 行列表核对中文浅色和英文深色管理员键盘展开、编辑、风险提示与取消，取消仅发预览。只读用户展开无写入口。组件及 Go 回归覆盖旧预览、角色、拒绝审计、身份替换、局部失败和中断。限制 Vitest 为两个工作进程后 `make check` 通过，含 60 项前端测试。未串联浏览器与来宾，未验证物理休眠、真实掉电或外部并发写入。删除保护另行验收。

集成 eabe01f 后在独立无网卡 Debian 13.8 KVM 复验。EXT4 系统盘第二分区启用 64 MiB 交换，池使用独立 512 MiB 非旋转虚拟 SCSI 盘。分别用直接设备路径和 UUID 配置交换，创建均通过。预览后停用交换，旧确认返回 changed。重新启用并预览后清零成功。把池成员分区、未知映射设备或交换文件写入来宾 fstab 的交换项，均返回 unsafe 且未创建目标。挂载目录别名覆盖重复斜杠、点段、八进制转义及父级和末段符号链接，均被拒绝。已按 GUID 核对并导出池，关闭清理来宾。

OpenZFS 2.3.9 原生 `zfs get -Hp` 与模块回读一致。quota、reservation 从非零值显式设置为 none 和创建时显式指定 none 均为 0、local，创建时省略则为 0、default。保留来源核对，三种情况均有回归。集成后 `make check` 通过，含 61 项前端测试。本轮未重复浏览器验证，未验证其他 OpenZFS 版本的清零来源。

## ZFS-006 ARC 与池事件

管理员展开池页监控区或在区内刷新时调用 `GET /api/zfs/monitor`。不接受参数，不延长会话，查询前后均复核管理员。无监控订阅或后台采样。会话连接断开、降权或切换账户时卸载监控区。普通池拓扑及巡检入口沿用各自权限。

ARC 与事件各自返回 state。ok 表示读取成功，partial 保留已核实的部分结果，unavailable 表示来源或所需能力不可用，failed 表示读取或解析失败。只有事件为 ok 且 items 为空时才表示无事件。mock 不生成监控样本。普通 Web 账户直接读取 /proc/spl/kstat/zfs/arcstats 的 size、c、hits、misses。前两项分别为当前字节数与目标字节数。命中率按累计命中次数除以命中与未命中之和计算，缺项或分母为零时未知。

Helper 仅接受固定单帧 `zfs events\n`，复用现有目录、套接字和对端检查。核实工具、模块与控制设备存在后固定调用 `/usr/sbin/zpool events -v`，C 语言环境、UTC，限时 1.5 秒，输出上限 8 MiB。事件使用独立的单执行槽。超时返回 failed 并释放 Helper 主循环，原工作退出前新事件请求返回 unavailable，不占用 SMART 与挂载共用的执行槽。只读内核队列，不跟随、不清空、不查池历史、不探测介质。对照事件标题和载荷中的类别、时间，按队列倒序保留最新 200 条可解析记录。未知类别统一为 other。队列会轮转，不能代替持久历史。

Helper 仅向 Web 返回状态、时间、白名单类别及关联所需的数字 GUID。Web 按当前已导入池清单中的唯一池 GUID 和池内唯一 VDEV GUID 核对名称和位置，不按历史名称或路径推断。显式 GUID 损坏时标记 partial 和未关联，保留时间与类别。仅成员 GUID 损坏时仍显示可核实的池名，缺少成员字段的池级事件无需成员关联。池清单失败仍保留事件时间与类别。HTTP 仅展示 Unix 毫秒、本次核实的池名与位置、类别和成员无法关联标记，不返回 GUID、路径、历史命令或原始载荷。页面按浏览器本地时间显示。

### ZFS-006 监控验收记录

基线 eabe01f。合成测试覆盖零值、缺项、重复字段、坏记录、未知类别、长队列、重命名、同名换池、成员与池身份冲突、响应脱敏、非法帧及读取中撤销会话。Chromium 以合成会话和数据在 1280 × 720 深色与 1440 × 900 浅色桌面分别验证中英文，核对键盘展开、刷新、命中率、200 行列表、空队列、403、断流隐藏事件和降权重连后仅订阅环境主题。最终 `make check`（61 项前端测试）、嵌入式 Go 测试和 ZFS、Helper、HTTP 包竞态检查通过。

独立无网卡 Debian 13.8 KVM、内核 6.12.121、OpenZFS 工具与模块 2.3.9。用两个一次性文件建立镜像池，关闭挂载与池缓存，离线第二个成员。普通 qishu 账户直接查询事件被拒绝，Helper 离线时 ARC 仍与内核统计一致，包括零次未命中。启用 root Helper 后，普通账户通过临时 Go 测试入口、实际会话及 HTTP 路由读取，状态变更时间与原生队列精确到毫秒一致，位置为 data.0.0.1。只读请求返回 403，未注册的事件订阅返回 400。已导出池、确认无池并关闭来宾。未验证物理休眠和真实介质故障，保持未勾选。

集成基线 7aa8bdea。合成事件回归区分池级事件、空值、零值、非法及溢出 GUID。使用 Go 虚拟时钟模拟无法取消的事件读取，核对超时返回、阻塞期间连续十次请求均不启动新工作、过期请求被拒绝和原工作结束后恢复。限制 Vitest 为两个工作进程后 `make check` 通过，含 62 项前端测试。ZFS、Helper、HTTP 包竞态检查通过。本轮未重复桌面与隔离来宾验证。

## ZFS-004 卷管理

详情沿用 ZFS-002 数据集树及属性来源。管理员在原生模式展开文件系统创建直接子卷，展开卷扩容。只读查询不经过 Helper。只管理已导入、在线、成员可关联且均报告非旋转的池。保守跳过的池没有写入入口，不提供唤醒选项。

`POST /api/zfs/volumes` 拒绝 URL 查询参数。JSON 请求体接受 create 或 grow、完整名称 name 和整数目标 mib。写入仅支持 ASCII 名称，子分量以字母、数字或下划线开头，其余可含点、冒号和连字符。预览返回原容量、目标容量和父级可用空间的十进制字节串及单次票据。确认附原请求、ticket、confirmed=true。拒绝同名创建、等容、缩容、未对齐及增量超出父级可用量。使用原生默认预留策略，冗余、元数据和预留开销可能使实际可分配量更小，最终由 ZFS 裁决。发生冲突返回 409，重新读取后再预览。Helper 不可用或结果未知返回 503。详见[安全与恢复边界](security.md#zfs-004-卷变更)。

### ZFS-004 验收记录

- 基线 aecda55，`make check`（含 60 项前端测试）、Helper、disks、zfs 包竞态检查和 `git diff --check` 通过。合成测试覆盖系统挂载与未知根、交换设备、混合帧、只读直接请求、票据过期与跨会话、身份和配置变化、容量拒绝、写后结果未知及界面重新预览。
- 无头 Chromium 使用构建产物与合成响应，1280 × 720，中英、深浅、管理员及只读八组。检查 101 行无页面横向溢出、键盘展开及预览、Esc 取消无提交、只读隐藏入口、空列表和 403。加载态由组件测试覆盖。
- 独立 KVM Debian 13、内核 6.12.121、OpenZFS 2.3.9，使用 512 MiB 可丢弃虚拟 SCSI 盘与临时池。经 HTTPS 登录和双服务实际创建 8 MiB 卷，写入 1 MiB 随机数据，扩至 16 MiB。前后核对 volsize、块设备字节数和原数据。缩容、重名、容量不足、外部改变压缩、同名替换、重放、重启 Helper 后旧票据和设置 bootfs 后的预览均被拒绝。检查审计字段、成功动作与目标。停 Helper 后仍可查询，预览返回不可用。验证后导出池并关机。
- 未在真实系统池写入，未覆盖物理盘休眠、写入期间真实断电或断线、并发外部操作的最后竞争窗口及上层文件系统。保留未勾选。

#### ZFS-004 第一轮返修

快进至 eabe01f 后复用巡检解析的池 GUID，保留 ZFS-005 的接口与页面。卷接口以 409、503 分别声明拒绝与不可用或未知的错误码。补测 URL 查询参数、直接交换分区和系统成员隔离、未知交换、清单后 diskseq 变化或消失、写前成员变化拒绝、创建和扩容后成员摘要变化返回未知。正常写后允许可用量及预留属性变化。`make check`（含 61 项前端测试）、Helper、disks、zfs 包竞态检查及 `git diff --check` 通过。

独立无网卡 KVM Debian 13.8，内核 6.12.121，OpenZFS 2.3.9。来宾在另一块可丢弃磁盘启用直接交换分区，由 qishu 账户通过真实 Unix 套接字请求 Helper，在非旋转虚拟 SCSI 盘的临时池创建 8 MiB 卷并扩至 16 MiB。核对 volsize、块设备容量和 1 MiB 随机数据。额外启用交换文件后，32 MiB 扩容预览返回 unsafe，卷容量和数据不变。已停用交换、导出池并关闭来宾。写入期间成员变化仅做合成验证，未实测热拔插或物理休眠。本轮未重跑浏览器与真实 Web 登录。

#### ZFS-004 最终集成复验

基线 7aa8bde。属性和卷写入共用池身份核验及 `disks.PoolDevices`。卷读取前后都复核系统保护、池 GUID 和成员摘要，拒绝 altroot 或身份不一致。写后不以容量变化替代身份核对。Helper 对 dataset、volume、mount、request 的全部 16 种存在性组合做回归，仅单项允许进入对应校验。保留身份、实例、拓扑、交换保护、过期与结果未知回归。`make check`（含 62 项前端测试）、`go test -tags embedded ./...`、Helper、HTTP、disks、zfs 竞态检查及 `git diff --check` 通过。

无头 Chromium 使用本轮构建和合成响应，1280 × 720，中英、深浅主题、管理员和只读共八组。101 行列表核对横向布局、键盘展开，管理员分别预览属性编辑、创建卷和扩容，取消后断言只有三次预览且目标正确。只读无写入口，空列表与 403 能区分。

无网卡 KVM Debian 13.8、内核 6.12.121、OpenZFS 2.3.9，使用最终构建、独立 512 MiB 虚拟 SCSI 盘和另一块盘上的直接交换分区。交换已启用且列入 fstab。来宾 qishu 账户经 Unix 套接字调用 Helper，创建数据集并核实 compression 为本地 lz4，再创建 8 MiB 卷，写入 1 MiB 随机数据，扩至 16 MiB。核实 ZFS 与块设备字节数，原数据逐字节相同。分别验证缩容、fstab 追加无法确认的交换来源、额外启用交换文件和以 altroot 重新导入池后均拒绝预览。再次检查容量和数据不变，停用交换、导出池并关闭来宾。本轮未重跑真实 Web 登录，未注入物理热拔插、休眠或写入中断，保持未勾选。
