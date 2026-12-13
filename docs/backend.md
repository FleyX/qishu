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
