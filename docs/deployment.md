# Debian 13 手动部署与撤回

主动读取可能唤醒磁盘。同步升级 Web 和 Helper，刷新旧页面。SMART 检测仍需 smartmontools，ZFS 查询需 zfsutils-linux，连接测试和传输需 rclone，挂载和签名检查需 util-linux。缺失时检查环境诊断和各页依赖提示，禁止将历史数据当作实时读数。本次不增加运行依赖。

本节手动操作仅用于隔离测试机。生产入口见[手动部署生产实例](#手动部署生产实例)。保留本机控制台，使用合成账户。构建机执行 `make setup && make check && go test -tags embedded ./...`，将同架构的 bin/qishu 和 deploy/systemd 下两个单元通过可信通道送入虚拟机，传输前后比对 SHA-256。下列命令从该目录执行，维护操作使用虚拟机 root，面板命令降为专用账户。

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

native 备份需要状态目录下可用的 https.pem。仅执行 admin-init 后尚未生成该文件时，备份会失败。先在隔离网络完成首次 HTTPS 启动并核对指纹，再按下文验证手动执行。参见[定时备份与恢复复验](vm-regression.md#第二轮深度验收)。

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

## 开发完成后自动部署

每次功能开发完成且本地检查通过后，由开发助手在仓库根目录执行 `./local/deploy-test.sh`，成功后打印实际访问链接。日常构建、单独运行 `make check` 和 CI 不触发部署。脚本与连接信息 `local/test/test-vm.md` 均仅保留在本地。缺少脚本或无法核实目标时报告阻塞，不改用其他主机。

仅操作指定的隔离 Debian 虚拟机。按上文核对 SSH 主机身份、版本、架构、安装归属和备份条件，区分首次安装与升级。root 用于维护，Web 以专用普通账户运行。保留已有账户和配置。遇到冲突停止，失败时按上文恢复并说明现场状态。

自动部署首次安装时创建专用系统账户并安装双服务。仅在确认全新安装后初始化面板管理员 `admin`，生成随机密码并保存到构建机 Git 忽略的 `local/test/` 下，仅属主可读写（0600）。只打印凭据文件位置，密码不得进入命令行参数或日志。升级前自动备份，保留账户、密码、数据库、配置和证书。即使本地凭据文件丢失也不重置账户。部署失败时仅在可确认安全的情况下自动恢复，否则保留现场并报告。

自动部署仅核对产物摘要、服务状态和监听信息。默认链接格式为 `https://虚拟机地址:7380`，以实际配置为准。无法确定外部地址时说明原因。部署成功不代表功能验收通过。

## 手动部署生产实例

CORE-014、AUTH-004。生产入口需要用户在交互终端手动发起。禁止在开发完成后自动调用，测试、普通构建和 CI 均不调用。禁止将生产 NAS 用于开发、回归或故障演练。当前验收范围仍为隔离环境，观察模式仍会写入面板自身状态，可能唤醒物理磁盘。部署前自行核对网络范围、恢复副本和控制台通道。

- 本地私有目录 `local/` 权限 0700，仅在根部保留两个入口。测试信息、口令和证书放在 `test/`，生产口令放在 `prod/`，手动留存的日志按环境放在 `logs/test/`、`logs/prod/`。不向 Git 提交实际地址、凭据、日志或私钥。
- 首次准备入口时将[生产模板](../deploy/vm/deploy.sh.in)复制为 `local/deploy.sh`（0700），仅在本地将占位符替换为固定的 `root@域名`。要求 Debian 13、同架构、[部署工具](vm-deployment.md#本地准备)、已有 SSH 密钥登录和独立核实过的 known_hosts 记录。禁用个人 SSH 配置、密码回退及自动接受主机密钥。不会安装依赖或修改 SSH、防火墙、存储和共享配置。
- 在仓库根目录运行 `./local/deploy.sh`，无参数。依次执行 `make check`（包含构建）和 `go test -tags embedded ./...`。通过单次 SSH 连接核对身份、系统、架构和安装归属。打印目标、安装类型和构建摘要后直接传输产物，无需输入主机名。安装前再次核对安装状态。测试和生产清单不可互换。
- 首装默认正常管理，独占创建 `local/prod/admin.password`（0600），不创建观察开关。Web 首次签发的自签名证书附带目标域名。默认通过 `https://目标域名:7380` 访问，先从可信控制台核对证书指纹。
- 生产升级和 `--manage` 在停服前创建私有目录 `/root/backup/qishu.YYYYMMDD-HHMMSS`，使用目标主机本地时间，重名时追加 `.1`、`.2` 等序号。停服后写入备份，旧备份保留原位。
- 普通升级保留已登记的运行模式、账户、配置、证书及数据。观察开关与清单不符时停止，不接管既有手动安装。沿用[停服备份和恢复边界](vm-deployment.md#安装与恢复)。仅在新版本启动前、已写文件及备份均可核实时自动撤回替换。首次安装中断、备份失败、新版启动后异常或断连时须人工复核，不覆盖旧库。
- 旧版只读实例需要恢复管理时，先检查活动会话、待投递通知、独立任务和访问策略。核对目标和模式后运行 `./local/deploy.sh --manage`。停服备份包含原观察开关。脚本更新两个服务的启动条件，复核原开关身份后移除，重启双服务，核验后登记管理模式。后续升级直接运行 `./local/deploy.sh`。恢复管理后告警、投递和任务归档会恢复运行，原有管理员会话可重新执行管理操作。
- 启动前后复核观察开关。核对双服务身份、套接字和监听后，用 Web 身份通过本机 HTTPS 检查健康路径，GET 应为 200，OPTIONS 在观察模式应为 403，在管理模式应为 405。该检查需要本机直连权限，不发起登录或业务操作。无法确认时尝试停服并保留现场。禁止在生产实例执行来宾回归。

## 手动发起真机测试

登录、重扫、浏览器操作、业务接口验证、异常演练和性能基准等测试仅在用户明确发起后执行。上文手动流程中的功能验证步骤同样适用此限制。

1. 用户可说“发起真机测试，验证 MON-001 和 MON-002”。按本次指定的功能编号确定用例和允许的变更范围。
2. 核对 SSH 主机身份、系统版本、架构、现有安装和恢复条件。身份不符或资源冲突时停止。仅使用合成数据，root 用于维护，Web 以专用普通账户运行。
3. 核对已部署版本。验证功能与异常路径，核对原生系统状态。失败时按上文恢复本次变更，保留既有数据，不自动卸载。
4. 记录构建版本、环境、功能编号、预期与实际结果、未覆盖项及恢复情况。共享记录去除地址、凭据及原始日志。虚拟机未暴露的硬件能力单列为未验证。

## 只读观察模式

CORE-014 以下切换和验证步骤仅用于隔离 Debian 13 测试机。使用同一构建的 Web 和 Helper，确认 /etc/qishu 及其父目录由 root 持有且非特权账户不可写，提前核对是否有正在执行的操作、待确认访问修改、待投递消息及独立任务。开关不取消已受理的系统作业。不要将它用于隔离既有外部任务或替代备份。

1. 停止 qishu-web 和 qishu-helper。核验 /etc/qishu/observe 不存在且不是链接，使用 root 独占新建该空文件，模式 0644。已有未知对象保留并调查。
2. 依次启动 Helper、Web。重新登录后检查页首只读提示、会话 observation=true，运行[拒绝与只读测试](../tests/vm/README.md#第二轮深度回归)。双服务必须一起切换，禁止仅凭菜单判断模式。
3. 恢复管理前核对待投递队列、计划和审计。停双服务，仅移除之前创建且身份未变的开关，依次启动 Helper、Web，重新登录复核。若保留观察模式则保持开关不动。

该模式仍写入面板自己的数据库、会话、审计、历史和证书。独立 systemd 任务、已授权脚本、外部服务、本机维护命令继续按原权限运行。停止新通知投递不代表丢弃此前排队的消息。模式边界见[安全规范](security.md#只读观察模式)。
