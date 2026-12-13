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

QISHU_LISTEN 默认 127.0.0.1:7380，只接受回环 IP 和非零端口。Vite 的 /api 代理固定指向该默认地址。QISHU_MODE 默认为 mock，可选 native。当前只校验和记录模式，没有模拟指标、真实采集或系统写入。helper 尚不可用。

## 验证路径

1. 启动开发双进程，确认 /api/health 经代理返回 ok。切换语言、主题和侧栏，刷新检查偏好。退出两个服务以释放端口。
2. make check 后执行 go test -tags embedded ./...。启动 bin/qishu serve，访问 http://127.0.0.1:7380，确认 HTML、Logo、JS 和 CSS 均可读取。/api/unknown 应返回 JSON 404。
3. 需要 ARM64 构建时，在生成 web/dist 后运行下列命令。交叉编译无法证明真实机器上的兼容性。

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags embedded -o bin/qishu-arm64 ./cmd/qishu
```

## 后续测试

解析器覆盖未知参数、损坏配置、冲突与回滚失败。验证只读角色不能触发变更或读取秘密。模拟正常、空、降级、任务失败及大规模资源。真实写入只在隔离 Debian 虚拟机进行，演练失败恢复及停用面板后业务连续性。按风险选择测试，不设全局覆盖率门槛。
