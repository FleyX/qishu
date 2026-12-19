<img src="web/public/logo.svg" width="80" alt="栖枢">

# 栖枢 Qishu

面向个人 NAS 和 HomeLab 的自托管 Linux 管理面板。首期面向 Debian 13 单机，目标是逐步替代 Cockpit 中常用的存储、共享、任务和系统管理功能。

**Phase 1 基础运行已通过[隔离验收](docs/validation.md)。** Web 仅允许普通账户启动。可以启动本地 Web 服务，切换主题、语言和导航。概览显示主机、[实时趋势](docs/development.md#实时概览)和环境摘要，管理员可在[环境诊断](docs/development.md#环境扫描)重扫。native 默认启用自签名 HTTPS。支持本机初始化面板管理员、登录和本人改密。面板管理员可管理账户、调整角色、[编辑和恢复面板策略](docs/development.md#面板设置与恢复)并查看[安全审计](docs/security.md#面板账户与审计)。开发与回归仅限隔离测试。健康接口只表示 HTTP 服务能响应。

隔离 Debian 13 测试机见[手动部署、恢复与卸载](docs/deployment.md)、[只读观察模式](docs/deployment.md#只读观察模式)和[来宾回归矩阵](docs/vm-regression.md)。

开发完成后只用 `./local/deploy-test.sh` 部署测试虚拟机。生产入口 `./local/deploy.sh` 仅供用户[手动部署生产实例](docs/deployment.md#手动部署生产实例)，新安装默认正常管理，升级保留原模式，未做生产业务验收。

## 本地运行

准备 Go 1.27.5、Node.js 26、pnpm 12 和 GNU Make。首次构建需联网获取依赖。

```sh
make setup
make build
export QISHU_DATA_DIR="$(mktemp -d)"
./bin/qishu admin-init owner
./bin/qishu serve
```

按提示输入 8 至 72 字节的测试密码。保留临时目录路径，再次启动沿用同一目录。访问 [本机面板](http://127.0.0.1:7380)，按 Ctrl+C 退出。构建物包含前端资源，运行时无需 Node.js。开发热更新、配置和检查命令见[开发指南](docs/development.md)。

## 设计目标

- 系统持有业务配置。通过 SSH 修改后，面板重新核对状态再写入。
- 使用 systemd 独立运行任务。停止或卸载面板时保留共享、任务和数据。
- 主动读取可能唤醒休眠磁盘，后台采集避免唤醒。优先验证低负载下的常驻开销。
- Go + Chi 提供内部接口，Vue 3 + Element Plus 提供桌面界面。已提供[独立 Helper 与双服务单元](docs/development.md#双服务)，SQLite 保存[面板状态](docs/database.md)。

## 项目导航

先读[开发约定](AGENTS.md)。[功能清单](docs/features.md)记录可追踪事项，[路线图](docs/roadmap.md)说明交付顺序。

- [系统架构](docs/architecture.md) · [安全边界](docs/security.md)
- [后端规范](docs/backend.md) · [前端规范](docs/frontend.md) · [交互与视觉](docs/design.md)

尚未选定开源许可证。
