# Debian 13 手动部署与撤回

仅用于隔离测试机。保留本机控制台，使用合成账户。构建机执行 `make setup && make check && go test -tags embedded ./...`，将同架构的 bin/qishu 和 deploy/systemd 下两个单元通过可信通道送入虚拟机，传输前后比对 SHA-256。下列命令从该目录执行，维护操作使用虚拟机 root，面板命令降为专用账户。

## 首次安装

确认没有同名账户、组、程序、服务、运行和状态目录或其他面板实例。若已有 /etc/qishu，只允许沿用可信、不可由普通用户写入的父目录，保留现有任务及 ACL。检查专用子目录和单元覆盖文件均不存在。遇到冲突停止，不改旧文件权限。提前限制测试网络，默认双栈监听 7380，不自动改防火墙。

```sh
useradd --system --user-group --no-create-home --shell /usr/sbin/nologin qishu
install -d -o qishu -g qishu -m 0700 /etc/qishu/panel /var/lib/qishu
runuser -u qishu -- sh -c 'umask 077; echo "{}" > /etc/qishu/panel/config.json'
install -m 0755 bin/qishu /usr/local/bin/qishu
install -m 0644 deploy/systemd/qishu-web.service deploy/systemd/qishu-helper.service /etc/systemd/system/
mkdir /etc/systemd/system/qishu-web.service.d
printf '[Service]\nEnvironment=QISHU_CONFIG=/etc/qishu/panel/config.json\n' > /etc/systemd/system/qishu-web.service.d/panel.conf
systemctl daemon-reload
panel() {
    runuser -u qishu -- env QISHU_MODE=native QISHU_CONFIG=/etc/qishu/panel/config.json /usr/local/bin/qishu "$@"
}
panel admin-init owner
systemctl enable --now qishu-helper qishu-web
systemctl status qishu-helper qishu-web
panel doctor
openssl x509 -in /var/lib/qishu/https.pem -noout -fingerprint -sha256
```

在终端输入独立口令。新终端需重定义 panel。检查[双服务身份和探测](development.md#双服务)，确认 Web 无权更改 /etc/qishu/tasks。从隔离局域网访问 `https://虚拟机地址:7380`，核对证书指纹后登录，重扫并在后台操作、审计核对结果。禁止分发私钥。忘记密码用 `panel admin-reset owner`，旧会话立即失效。

## 升级与故障恢复

1. 核对本次管理的文件及是否有外部修改。结束待确认操作，记录账户、审计、扫描结果及既有任务运行时间。执行 `systemctl stop qishu-web qishu-helper`，确认均已停止。以 0700 新目录私密备份程序、两个单元、上述覆盖文件、面板配置与整个状态目录，保留元数据。例如在 Bash 下执行
   ```sh
   backup=$(mktemp -d /root/qishu.XXXXXXXX)
   cp -a /usr/local/bin/qishu "$backup/binary"
   cp -a /etc/systemd/system/qishu-{web,helper}.service /etc/systemd/system/qishu-web.service.d/panel.conf /etc/qishu/panel /var/lib/qishu "$backup/"
   ```
2. 运行 `panel db-check`，核对备份及空间。按首次安装的两条文件安装命令替换已核实的程序和单元，保留覆盖文件、账户和原目录。执行 `systemctl daemon-reload && systemctl start qishu-helper qishu-web`。检查状态、登录、重扫及原有记录。重启虚拟机后重复检查。
3. 失败时先停服，另存当前现场，查看 `journalctl -u qishu-web -u qishu-helper`。配置损坏时比对私密副本，保留坏文件，仅在确认无其他改动后恢复对应有效文件。数据库、历史或未决备份异常按[数据库恢复](database.md)和[配置恢复](development.md#面板设置与恢复)处理。版本不兼容时只在隔离副本验证匹配的旧程序与完整状态，核对数据缺口和旧会话风险后再切换。禁止重新初始化。
4. 访问变更后必须经新路径在 120 秒内确认。失联时等待原路径恢复，重新登录查 rollbackAccess。回退失败按[本机修复](development.md#访问配置待确认)停服备份后运行 `panel access-repair 7380`，恢复回环 HTTPS 后在本机登录再配置局域网。

## 停用和卸载

执行 `systemctl disable --now qishu-web qishu-helper`。核对原有 timer 及脚本仍按期执行。只停用时到此结束。卸载前核对安装清单、内容与所有权，外部修改保留人工处理。仅对本次安装且未被改动的文件执行

```sh
rm /usr/local/bin/qishu /etc/systemd/system/qishu-web.service /etc/systemd/system/qishu-helper.service /etc/systemd/system/qishu-web.service.d/panel.conf
systemctl daemon-reload
```

不按前缀批量删除或停用。保留专用账户、配置、数据库、证书、备份、脚本、任务、共享和数据。再次核对文件摘要、任务运行时间与业务结果。

## 内网通知目标

默认仅允许公网 HTTPS 443 和 SMTP 隐式 TLS 465。需要访问内网接收端时，本机管理员可在 qishu-web.service 的独立 systemd 覆盖文件中设置启动环境变量。以下为合成示例，部署时仅列出实际授权的组合。

```ini
[Service]
Environment="QISHU_NOTIFICATION_TARGETS=10.0.0.1:8443,[fd00::1]:2465"
```

使用英文逗号分隔，不加空格。仅接受 IPv4 私网地址（RFC 1918）或 IPv6 唯一本地地址（ULA）及 1 至 65535 的端口。禁止域名、网段、回环和链路本地地址。任一项无效会阻止 Web 启动，修正或移除后重新加载 systemd 配置并重启 Web。变量为空或未设置时无内网授权。

授权按 IP 和端口组合对所有通知渠道生效。接收端仍须使用受信任的 TLS 证书，证书应匹配渠道填写的域名或 IP。变更或撤销后重新加载 systemd 配置并重启 Web，不改动既有渠道。后续发送按新范围核验，已经发出的消息无法撤回。面板设置、渠道管理和设置历史均不能修改此变量。
