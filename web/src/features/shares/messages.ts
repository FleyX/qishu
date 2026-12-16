export const messages = {
  "zh-CN": {
    managedName: "受管共享",
    protocol: "协议",
    access: "访问",
    hasWriter: "包含读写授权",
    manage: "操作",
    lookup: "共享名、路径、用户或客户端",
    managedBoundary:
      "外部配置只读。移除共享保留目录和文件。服务状态不代表客户端已验证访问。",
    dualTitle: "同一目录的受管 SMB 与 NFS 授权",
    dualEmpty: "未发现路径相同的受管共享与导出。外部配置请另行核对。",
    dualUnknown:
      "无法核实双协议关联。请检查两项服务和配置，并另行核对外部授权。",
    dualPeer: "现有 {protocol} 授权",
    dualRisk:
      "SMB 使用本地账户和组，NFS 按客户端 UID/GID 判断身份，root_squash 将 root 映射为匿名身份。编号不一致、创建掩码或底层权限可能阻止另一方读写，同号身份也可能获得意外访问。移除一种协议会保留另一协议、目录权限和文件。请另行核对外部配置。",
    shadow: "SMB 共享历史版本",
    shadowNote:
      "仅支持 ZFS 数据集根。预览会读取快照，可能唤醒磁盘。授权用户可按快照当时的文件权限访问旧内容。请从客户端复制到新文件，并核对副本和原文件。",
    shadowFormat:
      "名称格式（detect 自动识别，utc 或 auto- 加 16 位小写十六进制代次）",
    shadow_ready:
      "{format} · 已匹配 {count} 个快照，跳过 {skipped} 个。已抽查只读挂载，请重新连接验证历史版本。",
    shadow_dataset: "共享路径必须是已核实的 ZFS 数据集根目录。",
    shadow_empty: "此数据集没有快照，无法启用历史版本。",
    shadow_naming:
      "没有匹配的快照。需要 UTC 时间 YYYYMMDD-HHMMSS，可带定时快照代次前缀。",
    shadow_ambiguous:
      "发现多种命名格式。请核对已有快照并填写 utc 或指定 auto- 代次。",
    shadow_access:
      "无法核实 .zfs/snapshot 目录或只读快照挂载，请检查访问权限。",
    shadow_module: "无法核实 shadow_copy2。请手动检查 samba-vfs-modules。",
    shadow_unreadable: "无法读取快照清单，请检查 ZFS 状态和权限后重试。",
    managedShares: "受管 SMB 共享",
    name: "共享名",
    path: "已有数据目录",
    comment: "说明",
    createMask: "文件创建掩码",
    directoryMask: "目录创建掩码",
    readers: "只读授权",
    writers: "读写授权",
    browseable: "可浏览",
    hidden: "隐藏",
    readOnly: "全部只读",
    inherit: "继承权限",
    inheritNote: "继承父目录权限会覆盖创建掩码。",
    smbRules:
      "填写本地用户名或 +组名，以空格分隔。多项授权重合时读写优先。禁用匿名访问，隐藏共享仍执行授权。",
    smbRisk:
      "将重载 Samba，新连接受底层权限限制。已有连接可能继续访问。移除共享保留目录、文件及其他协议。",
    smbRejected:
      "无法预览。核对名称、掩码、普通本地身份、目录挂载及配置是否变更，再刷新重试。",
    result_share_ok: "已核对 SMB 配置与服务。请用实际账户重新连接验证权限。",
    result_share_invalid: "完整候选配置或授权无效，未发布。",
    result_share_conflict: "预览失效或存在冲突。核对配置及残留文件后重新预览。",
    result_share_failed: "未发布，请核对目录和文件系统。",
    result_share_restored: "修改失败，已恢复并复核原配置及服务。",
    result_share_unknown:
      "发布或重载结果未知。暂停编辑，保留 shares.conf、.previous 和 .check，用 testparm -sv 核对配置及授权，并用客户端重新连接。仅在确认归属后手动恢复并重载。",
    intro:
      "配置接入只建立独立的空配置，不导入共享，不改目录和权限。外部规则继续由系统管理员维护。",
    refreshPreview: "重新预览",
    reading: "正在核对配置与服务…",
    ready: "外部配置 · 尚未接入",
    managed: "已接入 · 独立配置由栖枢维护",
    conflict: "配置归属冲突或存在不能安全写入的文件",
    denied: "权限不足",
    unreadable: "配置读取失败",
    invalid: "完整配置校验失败",
    missing: "缺少配置或依赖",
    active: "服务可访问",
    unavailable: "无法核实服务，请检查运行状态及本机访问权限",
    service: "服务",
    config: "配置",
    external: "外部共享或导出",
    none: "未发现配置项",
    smbPlan:
      "单独确认后，在 /etc/samba/smb.conf 末尾增加 include = /etc/samba/qishu/shares.conf，保留同目录原件并重载 Samba。可能影响新连接，须允许本机匿名列出可见共享。",
    nfsPlan:
      "仅创建 /etc/exports.d/qishu.exports，必要时创建父目录。保留 /etc/exports 和其他导出，不重载外部规则。",
    managedPlan: "无需再次接入，主配置及外部规则保持不变。",
    install: "请由系统管理员手动安装并核对服务",
    migration:
      "请先备份并核对主配置、引用及同名文件。由管理员手工整理冲突或迁移外部规则，验证现有客户端后再预览。禁止覆盖未知配置。",
    knownRefs: "共享中的已知身份引用",
    incomplete: "引用无法完整判定，不能据此删除用户或组。",
    noRefs: "未发现身份引用",
    usersLabel: "用户",
    groupsLabel: "组",
    start: "接入 {protocol}",
    instruction: "两分钟内输入完整目标路径 {path} 和当前面板管理员密码。",
    apply: "确认接入",
    result_ok: "接入完成，已复核配置与服务。",
    result_invalid: "候选配置校验失败，未发布。请核对主配置。",
    result_conflict: "确认过期、配置变动或目标不可写。请重新预览。",
    result_failed: "接入失败，请核对目录权限和文件系统。",
    result_restored: "接入未生效，已恢复并核对原配置和服务。",
    result_unknown:
      "结果未知。暂停写入，核对主配置、独立文件及 smb.conf.qishu-original，再用 testparm 或 exportfs -s 和客户端核实。仅在确认原件和归属后手动恢复。",
  },
  en: {
    managedName: "Managed share",
    protocol: "Protocol",
    access: "Access",
    hasWriter: "Includes write access",
    manage: "Actions",
    lookup: "Share, path, user or client",
    managedBoundary:
      "External settings are read-only. Removing a share keeps its directory and files. Verify client access separately.",
    dualTitle: "Managed SMB and NFS access to the same directory",
    dualEmpty:
      "No managed share and export have the same path. Check external rules separately.",
    dualUnknown:
      "Cannot verify linked access. Check both services and configurations, including external rules.",
    dualPeer: "Current {protocol} access",
    dualRisk:
      "SMB uses local users and groups. NFS uses client UID/GID values and root_squash maps root to an anonymous identity. Mismatched IDs, creation masks or filesystem permissions may block access. Matching IDs can grant unintended access. Removing one protocol keeps the other, directory permissions and files. Check external rules separately.",
    shadow: "SMB previous versions",
    shadowNote:
      "ZFS dataset roots only. Preview reads snapshots and may wake disks. Authorized users may access older data under historical file permissions. Copy to a new file from the client and verify both files.",
    shadowFormat:
      "Naming format (detect, utc or auto- and 16 lowercase hexadecimal generation digits)",
    shadow_ready:
      "{format} · {count} matched, {skipped} skipped. A read-only mount was sampled. Reconnect to verify previous versions.",
    shadow_dataset: "Use a verified ZFS dataset root as the share path.",
    shadow_empty:
      "This dataset has no snapshots. Previous versions cannot be enabled.",
    shadow_naming:
      "No matching snapshots. Use existing UTC YYYYMMDD-HHMMSS names with an optional schedule generation prefix.",
    shadow_ambiguous:
      "Multiple formats found. Check existing names and specify utc or an auto- generation.",
    shadow_access:
      "Cannot verify .zfs/snapshot or a read-only mount. Check access permissions.",
    shadow_module:
      "Cannot verify shadow_copy2. Check samba-vfs-modules manually.",
    shadow_unreadable:
      "Cannot read snapshots. Check ZFS and permissions, then retry.",
    managedShares: "Managed SMB shares",
    name: "Share name",
    path: "Existing data directory",
    comment: "Description",
    createMask: "File create mask",
    directoryMask: "Directory mask",
    readers: "Read access",
    writers: "Write access",
    browseable: "Browseable",
    hidden: "Hidden",
    readOnly: "Read only for all",
    inherit: "Inherit permissions",
    inheritNote: "Inherited permissions override the creation masks.",
    smbRules:
      "Separate local users or +group names with spaces. Write access takes precedence. Anonymous access is denied even for hidden shares.",
    smbRisk:
      "Samba will reload. Filesystem permissions limit new connections. Existing sessions may retain access. Removal keeps files, directories and other protocols.",
    smbRejected:
      "Cannot preview. Check the name, masks, ordinary local identities, mount and configuration. Refresh and try again.",
    result_share_ok:
      "SMB configuration and service checked. Reconnect with real accounts to confirm access.",
    result_share_invalid:
      "Invalid candidate or permissions. Nothing published.",
    result_share_conflict:
      "Preview expired or conflict detected. Check configuration and remaining files, then preview again.",
    result_share_failed: "Not published. Check directory and filesystem.",
    result_share_restored:
      "Change failed. Original configuration and service restored and checked.",
    result_share_unknown:
      "Publication or reload uncertain. Pause edits. Preserve shares.conf, .previous and .check. Inspect access with testparm -sv and reconnect. Restore and reload manually only after verifying ownership.",
    intro:
      "Setup creates an empty managed file. It imports no shares and changes no directories or permissions on shared data. System administrators retain control of external rules.",
    refreshPreview: "Refresh preview",
    reading: "Checking configuration and services…",
    ready: "External configuration · Not connected",
    managed: "Connected · Separate file managed by Qishu",
    conflict: "Ownership conflict or unsafe file",
    denied: "Permission denied",
    unreadable: "Cannot read configuration",
    invalid: "Full configuration validation failed",
    missing: "Missing configuration or dependency",
    active: "Service reachable",
    unavailable:
      "Cannot verify the service. Check its status and local access.",
    service: "Service",
    config: "Configuration",
    external: "External shares or exports",
    none: "No configured entries",
    smbPlan:
      "Confirm separately to append include = /etc/samba/qishu/shares.conf to /etc/samba/smb.conf, keep the original alongside it and reload Samba. This may affect new connections. Local anonymous listing of visible shares must work.",
    nfsPlan:
      "Create only /etc/exports.d/qishu.exports and its parent if needed. Preserve /etc/exports and other exports without reloading external rules.",
    managedPlan:
      "Already connected. The main configuration and external rules stay unchanged.",
    install:
      "Ask a system administrator to install manually and check the service",
    migration:
      "Back up and inspect the main file, references and conflicting files. Resolve conflicts or migrate external rules manually, test existing clients and preview again. Preserve unknown configuration.",
    knownRefs: "Known identity references",
    incomplete: "References could not be fully determined. Deletion is unsafe.",
    noRefs: "No identity references found",
    usersLabel: "Users",
    groupsLabel: "Groups",
    start: "Connect {protocol}",
    instruction:
      "Within two minutes enter the full target path {path} and your current panel administrator password.",
    apply: "Confirm setup",
    result_ok: "Connected. Configuration and service checked.",
    result_invalid:
      "Candidate validation failed. Nothing published. Check the main configuration.",
    result_conflict:
      "Confirmation expired, configuration changed or target unsafe. Preview again.",
    result_failed: "Setup failed. Check directory permissions and file system.",
    result_restored:
      "Setup failed. Original configuration restored and service verified.",
    result_unknown:
      "Outcome unknown. Pause changes. Inspect the main file, managed file and smb.conf.qishu-original. Verify with testparm or exportfs -s and a client. Restore manually only after confirming ownership and the original file.",
  },
};
