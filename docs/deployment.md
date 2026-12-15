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

若启用了[独立定时备份](#core-012-独立定时备份)，先停止其计时器并等待本次服务退出。升级时一并核对备份单元及覆盖文件，验证成功后再恢复计时器。恢复、清除和卸载前也要暂停计时器。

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

## CORE-012 独立定时备份

仅在隔离机上操作。先按[手动加密备份](backend.md#core-012-手动加密备份)完成离线密钥验证，核对公钥。恢复私钥丢失将无法解密对应备份。Web 手动副本仍在状态目录中，可选监控历史，独立计划只生成核心副本。计划由本机管理员通过 systemd 管理，Web 不浏览或清理独立目录。

确认下列目录、单元和覆盖文件没有同名对象或既有任务占用。另行传入 deploy/systemd 下三个备份单元并核对摘要。为备份预留独立空间，目录须由 qishu 持有，0700，无默认 ACL、无符号链接，与状态目录不能相同或相互嵌套。要求本地文件系统支持 flock、O_TMPFILE、目录同步和 user 扩展属性。使用独立挂载时须在服务覆盖文件配置 RequiresMountsFor 和相应的 AssertPathIsMountPoint，并核对挂载来源。默认示例使用本机目录，另行离线保存以防主机或磁盘损坏。

```sh
install -d -o qishu -g qishu -m 0700 /var/backups/qishu
install -m 0644 deploy/systemd/qishu-backup.service deploy/systemd/qishu-backup.timer deploy/systemd/qishu-backup-notify.service /etc/systemd/system/
systemctl daemon-reload
systemctl start qishu-backup.service
journalctl -u qishu-backup.service -n 10
systemctl enable --now qishu-backup.timer
systemctl list-timers qishu-backup.timer
```

默认每天主机时间 03:00 运行，错过触发后可补一次。调整时间时在计时器覆盖文件的 [Timer] 中先写空的 OnCalendar= 再写新的 OnCalendar。服务以 qishu 普通账户独立执行 `qishu backup-run`，不依赖 Web、Helper 或网络。可随时手动启动同一服务，沿用相同保留策略。服务覆盖文件的 [Service] 中用 Environment=QISHU_BACKUP_DIR=/var/backups/qishu 指定规范绝对路径，用 Environment=QISHU_BACKUP_KEEP=7 指定保留数量（1 至 1000）。同时对齐 Web 的模式、配置、数据目录、监听和保留天数等环境覆盖。更改后重载 systemd 并重新启动计时器。维护期间停止计时器，等服务退出，再操作面板状态。卸载时禁用计时器，仅移除已核对的三个备份单元和对应覆盖文件，保留所有副本和独立系统任务。

失败时核对服务退出码、journal 和管理员站内通知。数据库不可安全打开、锁冲突、磁盘满或进程被强杀时站内通知可能不可写。仅 OnFailure 通知单元通过 SupplementaryGroups=tty 获得终端组权限，保留 NoNewPrivileges=yes，不修改 qishu 账户组籍。该单元通过 wall 向允许接收消息的本机终端发送固定失败摘要，无登录终端时无法保证收到。检查空间、目录权限、挂载、公钥和已有副本，核对[保留边界](security.md#core-012-定时副本保留)后再手动运行。计时器不会自动重试失败的执行。

## CORE-012 本机停服恢复

仅恢复同机面板状态，使用上文的 panel 函数及与 Web 一致的部署环境。先确认来源、独立留存的密文摘要、机器身份与备份时期的管理员可信。克隆机共用 machine-id 时无法区分。保留原文件名，准备可读的密文和单独的离线恢复私钥。不要粘贴私钥到终端或作为参数。提前隔离网络，保留控制台，结束待确认操作，停止 Web、Helper 和独立面板备份，确认没有其他写入者。独立业务任务仍按系统调度运行。

1. 私密另存完整现场。当前配置须能加载且可安全替换，指定的状态目录须存在。检查配置目录和状态目录的可用空间，预留解密副本、原状态副本和 SQLite 事务日志。配置文件、历史、权限、ACL 或伴随文件异常先单独排查。使用与备份一致的数据库结构和部署模式。核对 Web 服务、定时备份服务和恢复命令的 QISHU_TASK_DAYS、QISHU_NOTIFICATION_DAYS。未设置时均按 90 天计算。若有效天数不一致，命令在切换前停止并列出备份和当前值，不改部署环境。先核实两处部署设置，避免上线后按较短保留期清理恢复的摘要。
2. 在本机执行 `panel restore "$archive" < "$offline_key"`。两个变量分别指向可信密文和离线文件。命令只从标准输入读一把 X25519 私钥，执行后断开离线介质。失败不要自动重试。
3. 成功输出原状态目录 restore-*-complete/old。按原路径对应核对 qishu.db、metrics.db、settings-history.json、https.pem 和配置原文（另存为 config.json）。未包含监控历史时，原历史仅留在保留目录，下次采样新建历史库。配置环境覆盖项、内网通知授权、现有备份公钥和独立备份保留。原件及暂存目录含秘密和旧会话，按凭据保护。
4. 运行 `panel db-check`，核对监听、可信代理、证书指纹、账户和角色。必要时先用 admin-reset 重置旧管理员密码。在隔离网络启动服务并重新登录，核对审计、偏好和告警策略。重扫环境，按主机现状核实 UID/GID、挂载身份、共享、定时器、脚本和保护目标，重新授权所需目录。核实通知目标并轮换凭据，必要时删除并重建实例，再逐项确认启用。禁止直接重试结果未知的系统操作。确认安全后再恢复网络和独立面板备份。

若出现 restore.pending，保持停服并私密另存整个现场。old 中是切换前已同步的原件，new 中是剩余候选，活动路径可能只切换了一部分。逐项对照配置路径及上述文件的内容、缺失情况、权限和审计，在隔离副本上核验一致的整套状态。若回退至 old，须先隔离旧会话、目录授权和出站队列，禁止直接上线。核实并恢复一致状态后再由本机操作者移出未决目录，重新执行第 4 步。仅有 restore-数字 暂存目录说明尚未开始切换，末次目录同步失败时还须核实 -complete 目录。不能判断时保留现场，禁止删除标记强启。

## CORE-012 本机停服清除

这是不可撤销的面板重置。仅在隔离环境演练。没有 Web、Helper 或无人值守入口。使用首次安装的 panel 函数，核对与 Web 完全相同的部署环境、配置文件和状态目录。命令要求能核实原面板库，不能用来修复损坏的库。

1. 保留控制台并隔离网络。结束待确认操作，停用独立面板备份调度并等到本次执行退出，停止 Web 和 Helper，确认没有管理员命令、旧版实例或其他写入者。独立业务任务继续运行。记录原证书指纹、独立密文摘要、主机资源和业务结果，先验证可用的独立备份及离线恢复私钥。
2. 检查配置和状态目录。先按[恢复流程](#core-012-本机停服恢复)核实所有 restore.pending、restore-数字 和 restore-数字-complete，另行安全处置或移出并隔离这些现场。它们可能含明文旧会话、渠道秘密和私钥。核对散落的配置临时文件、明文快照、旧副本和 SQLite 伴随文件。来源不明时停止，禁止按前缀删除。
3. 在本机终端执行 `panel reset`。核对显示的路径和数量，按提示输入大写 RESET、一个空格和完整状态目录。命令清除主库、监控库、策略历史、HTTPS 证书与私钥、备份公钥绑定及核验通过的迁移副本。配置恢复默认，仅文件指定的 native 模式保留。环境覆盖项及系统单元不变。清除不会擦除介质、快照、外部副本或系统日志。
4. 成功后继续隔离网络。核对监听和代理策略，默认 native 可能重新监听所有地址。执行 `panel admin-init owner` 设置新密码，再运行 `panel db-check`。启动服务时重新生成 HTTPS 证书，按首次安装步骤核对新指纹，确认旧会话失效。重扫并复核系统资源、原有任务执行、共享与业务数据。对照备份摘要和离线私钥，重新配置备份公钥并验证新副本后再恢复调度。旧备份仍须用原私钥解密，恢复旧备份会带回旧账户和证书。

若出现 reset.pending 或目录同步结果未知，保持停服，私密另存现场。可能已重置配置或删除部分文件，无法自动回滚。对照上述清单逐项确认，选择在隔离目录验证完整可信副本后按恢复流程重建，或人工完成已确认的清除。确认整套状态一致后才可移出未决标记。不要直接重试、强启或将旧库直接上线。
