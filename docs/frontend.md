# 前端规范

web/src/main.ts 安装 Vue Router、Pinia、Vue Query 与 Vue I18n。App.vue 负责桌面外壳，features/environment/Environment.vue 复用概览与管理员诊断视图。新增模块按 features/<领域> 组织页面、查询和局部组件。两个模块真正复用时再提取到 components。使用 script setup 和严格 TypeScript。

- 页面拥有独立 URL，详情可直接刷新。筛选、排序和分页在适用时进入路由查询参数。仅注册可用菜单，当前未知地址回到概览。
- api.ts 的 request 接收相对 API 路径，例如 request('health')。统一解包 data 并抛出 ApiError。业务请求与返回值使用 [契约生成类型](../web/src/openapi.d.ts)。调用端区分断网（offline，状态 0）、权限不足（403）和资源缺失（404），不能把异常显示成空列表。
- Vue Query 负责远程缓存、失效和刷新。查询键包含资源及筛选条件。Pinia 仅保存跨页面客户端状态。组件内草稿用局部状态，刷新时保留正在编辑的输入。
- 使用 Element Plus 原生组件和表单校验，按需导入组件及对应样式。中英文字同步维护，组件语言包、文档语言和标题随选择更新。禁止远程字体及 CDN 依赖。
- ECharts 和 CodeMirror 6 在相应业务落地时按需加载。组件卸载时释放订阅、图表、编辑器和定时器。测试使用 Vitest 与 Vue Test Utils，重要用户路径后续加入 Playwright。

## SYS-001 服务页

/services 复用统一客户端、会话与事件断连状态。列表可按名称过滤，保留 systemd 原生状态值。管理员打开详情后展示依赖、可用动作与限制，栖枢任务链接至计划任务。每次预览重新加载详情，L2 确认中断范围，L3 另输入完整名称和当前密码。取消、降权、断连降级或离页清除凭据及票据，忽略旧请求。断线后回到服务页刷新，并通过安全审计查看提交记录。
