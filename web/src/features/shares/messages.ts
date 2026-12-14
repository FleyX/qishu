export const messages = {
  "zh-CN": {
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
