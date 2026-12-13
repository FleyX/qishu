# 系统架构

## 当前链路

`cmd/qishu` 分发子命令。serve 通过 internal/config 校验普通账户身份、加载配置文件与环境变量并检查私密目录，交给 internal/app 管理 HTTP 生命周期。internal/httpapi 区分 API、静态资源与前端路由。开发时 Vite 代理 API，构建时通过 embedded 标签把 web/dist 放入二进制。helper 独立监听 /run/qishu/helper.sock，支持自身端点诊断、受限的任务执行证据查询和计划任务编辑及脚本版本恢复。native Web 通过 internal/helper 探测能力，直接通过系统总线读取定时器清单。Web 核验管理员权限后通过 Helper 打开、预览或保存任务。Helper 离线不阻断 HTTP，历史可回看已保存的摘要，日志和编辑不可用。

## 目标链路

浏览器 → 普通账户 Web 服务 → Unix Socket → root Helper → Linux 原生接口。两个 systemd 服务运行同一文件。Web 负责认证、业务规则、存储、通知和操作跟踪。Helper 只暴露明确定义的特权动作；能以普通权限读取的资源不经 Helper。模块通过实际需要的窄接口隔离 Linux 和测试实现，暂不实现节点协议。

| 数据 | 权威来源 | 写入约定 |
|---|---|---|
| 池、数据集、快照 | ZFS | 操作前核对目标，操作后重新查询 |
| SMB | 主配置 include /etc/samba/qishu/shares.conf | 主配置接入单独确认，日常仅改独立文件 |
| NFS | /etc/exports.d/qishu.exports | 检测其他 exports 冲突，不改其他文件 |
| 任务 | /etc/systemd/system/qishu-*.timer 和对应 service | 脚本在 /etc/qishu/tasks/，无面板运行依赖 |
| 服务、日志、账户 | systemd、journald、Linux 和 Samba | 保留外部变更，面板身份独立 |
| 面板状态 | /var/lib/qishu/qishu.db | SQLite 保存账户、会话、审计、通知及附加信息 |
| 历史指标 | /var/lib/qishu/metrics.db | 内存聚合，批量降采样，可关闭和迁移目录 |

配置放在 /etc/qishu/，运行时套接字放在 /run/qishu/，历史版本放在 /var/lib/qishu/history/。手动迁移旧共享和 Cron，禁止自动重建。未知资源标注部分可管理、只读、不可用或未安装。缺失依赖仅在用户确认安装方案后处理。

关闭 Web 或丢失面板数据库不应停止已有任务、存储和共享。面板历史、告警、通知可能中断。卸载保留配置和数据，清除专属状态需另行确认，禁止递归删除包含任务脚本的目录。

## 资源预算

空闲常驻内存以双进程合计低于 100 MiB 为初步目标，记录测试环境和采样窗口后再评价。指标保留建议为近一小时 5 秒、一天 1 分钟、一周 5 分钟、30 天 15 分钟、一年 1 小时。无人访问降低频率。休眠磁盘显示最后采样时间，不为刷新温度主动唤醒。
