# Phase 6 · 用户与共享联合验收

## 复验环境

在隔离的 amd64 开发机仓库根目录执行。需要 Go、Node、pnpm、Docker、Debian 13 的 main 和 contrib 软件源，以及编译内核模块所需的空间。脚本无须宿主的 KVM、ZFS 或 NFS 服务。

```sh
make setup
make check
bash tests/joint/run.sh
bash tests/nfs/run.sh dual
bash tests/shadow/run.sh
```

本次按 [联合脚本](../tests/joint/run.sh) 分步构建和执行，使用无特权 Debian 13 临时容器中的 QEMU TCG，2 GiB 内存、4 GiB 临时 EXT4 根盘，Linux 6.12、Samba 4.22.11、OpenZFS 2.3.9。来宾不接外网，不映射宿主目录或设备。Debian 客户端和服务端通过 veth 与独立网络命名空间通信，共用来宾内核。[部署](deployment.md)的两个 systemd 单元分别以专用普通用户和 root 运行。[测试入口](../tests/joint/joint.py)使用来宾证书、HTTPS 会话、Origin、CSRF 和当前管理员密码访问 Web，经 Unix Socket 进入 Helper。判据为 `QISHU_JOINT_OK`，中断时丢弃本次来宾磁盘，不复制账户库或日志。

以下“本次”均为真实系统接口和合成业务数据。双协议移除、历史恢复及旧文件副本沿用同阶段已通过的独立验收，见下表。合成接口和故障注入分别列明。

## 身份与目录

- **USER-001**　本次创建普通组和带家目录的用户，分别删除后核实原家目录与数字 UID/GID 保留。新组和用户自动跳过这两个编号，手动指定旧编号时预览返回复用警告。默认账户无家目录，Shell 为 nologin。重置密码、锁定、解锁后用 passwd 验证状态，开启 Bash 后从非特权账户用新密码执行 su 核实 UID，随后关闭交互登录。主组仍有用户时拒绝删除。普通用户运行的五秒 timer 阻止删除该用户，调整主组及附加组的预览列出该 timer，确认后 id 与预期一致。另以未开通 Samba 的用户和空组作为共享读者，两个删除预览均明确返回 shareInUse。
- **USER-002**　本次新建目录，stat 核实 UID、GID、2770。对包含 120 个普通文件的目录仅增加组写权限，预览 121 个变更，默认 ACL 子树、符号链接和 tmpfs 子挂载分别跳过一次。后台出现成功项后取消，逐文件统计组写位与成功数相等，成功加剩余等于 121。取消时机决定具体数量。getfacl 输出及两处跳过的子文件权限保持不变。
- **USER-002 快照故障**　在文件型虚拟设备上建立 POSIX ACL 的 ZFS 数据集。仅在来宾内临时包装 zfs，用原工具抢先创建同名快照，随后 Helper 的真实创建命令失败。返回 unknown、stop=snapshot，目录和样本仍为 0755、0644，保留现场快照。恢复原工具并重新预览后，快照成功，两个对象改权完成，样本现为 0600，快照内仍为 0644。
- **USER-003**　本次在独立 Linux 账户上显式创建 Samba 身份，新连接能写入。此前 [TestSambaIsolated](../internal/modules/identities/samba_integration_test.go) 已在 Debian 13 临时容器逐次新建连接，验证停用、停用期间改密、启用、再次改密、旧密拒绝和删除后拒绝，保留本地身份、密码与文件。

## 协议、恢复和数据

| 编号 | 验证及实际结果 |
| --- | --- |
| SHARE-001 | 本次用最小独立 Samba 配置和空 NFS 导出，经两次独立确认接入。初次排查时含未识别选项的 Samba 配置使引用不完整，删除预览被拒。此前[外部共享接入](backend.md#share-001-验证范围)已核对原件和外部样本。 |
| SHARE-002、003 | [实际 SMB 客户端](../internal/modules/shares/smb_integration_test.go)已验按用户和组读写、只读拒写、匿名及未授权拒绝、隐藏后直接访问、底层权限拒写、创建掩码及继承。该容器替换了 overlay 目录证据，本次补用原生 EXT4 与真实身份。 |
| SHARE-004 | [真实 ZFS 历史版本](backend.md#share-004-验证范围)已验无快照、名称不兼容、列出 UTC 版本、读取旧内容并另存副本，当前文件未变。未授权用户和受限旧文件拒读。 |
| SHARE-005、006 | [NFSv3 实挂](../tests/nfs/run.sh)已验 IPv4 读写、只读拒写、拒绝挂载和 root 映射。两种映射的属主分别是 65534/65534、0/0，含 IPv6 地址和网段的实际导出表符合预览。移除后保留外部规则与样本。 |
| SHARE-002、005、007 | [双协议来宾](../tests/nfs/dual.sh)已验同目录互读，分别先移除 SMB 和 NFS，另一协议仍可新建连接读写。恢复 NFS 第 3 版和 SMB 第 2 版，核对目录和样本 inode、权限、属主及内容。 |

**SHARE-003、006、007**　本次分别在 SMB 和 NFS 更新预览后向外部 exports 追加注释，两次确认均返回 conflict，外部修改保留。另在临时来宾内只干预第一次重载的执行环境。SMB 暂时移走 smbd 的 PID 文件，NFS 仅在重载子进程的私有挂载空间将状态目录设为只读。实际 smbcontrol 和 exportfs 返回非零。解除故障后 Helper 分别回退、重载并复核，结果均为 restored。逐字节比较旧配置，确认无残留 previous，重新连接验证写入。没有伪造重载返回值。

## 停用和卸载

本次分别在在线、故障恢复后、停用后和卸载后验证。先 disable --now 两个面板单元并逐一核实 inactive。再按安装清单移除面板程序、两个单元及覆盖文件，执行 daemon-reload。每个阶段都核实匿名 SMB 访问被拒，再用新的 smbclient 会话上传不同样本，重新挂载 NFSv3 读取并比较，再由 NFS 写回，核实 SMB 文件的账户 UID 和新主组、NFS 文件的 65534/65534 与内容。最初的两份样本在卸载后仍保留。

独立系统 timer 每五秒以该普通用户执行磁盘上的脚本。每个阶段都等待新追加的 UID，核对与原 UID 一致。此处测试已有原生任务，面板创建的任务另见[独立执行验收](development.md#重试与独立执行隔离验收)。

## 权限、审计与合成检查

- 本次另建只读面板账户，直接请求创建组、共享历史、管理审计均为 403。只读身份清单无家目录和 Samba 状态。检查管理员审计最近一页，两个重载故障均有 pending 和 restored，未检出本轮面板、Linux 或 Samba 密码。
- `make check` 通过，含 124 个前端测试。[HTTP](../internal/httpapi/auth_test.go)、Helper 帧和模块测试覆盖只读及越权请求、换目标、确认、过期、响应丢失、审计脱敏和部分结果。[历史回归](../internal/modules/shares/history_test.go)对两个协议各生成第 21 版，确认仅保留当前和第 2 至 20 版，第 1 版不可恢复，恢复第 2 版不改变样本。恢复时外部并发写入和证据不足保留现场由合成故障覆盖。
- Chromium 1280 × 720 加载本次构建的三个页面，拦截 API 并模拟会话及事件流。中文和英文、深色和浅色、管理员和只读用户共 24 组。核对页面无横向溢出，管理员通过 Tab 到达用户组关系、删除组或协议接入按钮，Enter 打开，Tab 移动焦点，Escape 关闭。只读角色无管理按钮。组件测试另覆盖加载、空、异常、撤权及部分失败恢复提示。
- 浏览器合成接口和来宾 HTTPS 分开验证。未覆盖独立物理客户端、Windows、NFSv4、IPv6 实挂、整机重启、生产 NAS 或物理介质故障。
