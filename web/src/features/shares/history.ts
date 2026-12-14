export const messages = {
  "zh-CN": {
    title: "共享配置历史",
    scope:
      "每种协议保留最近 20 个版本（含当前）。时间为旧配置归档时间。恢复会替换该协议的全部受管配置并重载服务，不改目录、文件、快照或其他协议。预览 SMB 历史版本授权时会核对快照，可能唤醒磁盘。",
    read: "查看 {protocol} 历史",
    empty: "尚无旧版本。",
    loading: "正在核对配置和授权…",
    compare: "比较并预览恢复",
    archived: "归档时间",
    version: "版本",
    same: "与当前受管配置相同，无需恢复。",
    before: "当前配置 · 变更项",
    after: "恢复后 · 变更项",
    none: "无",
    confirm: "两分钟内输入版本号 {id} 和当前面板管理员密码。",
    submit: "确认恢复",
    smb: "按当前本地身份重新授权，请核对同名账户、组成员和目录权限。已有连接可能保留原权限。启用历史版本可能重新开放已删除文件的旧内容。",
    nfs: "请核对客户端范围与读写权限。no_root_squash 保留远端 root 权限，async 可能在故障时丢失尚未落盘的数据。",
    ok: "已恢复并核实配置与服务。请用客户端新连接核对实际授权。",
    restored: "操作失败，已回退并复核原授权。",
    unknown:
      "结果未知。暂停编辑并保留受管文件、.previous 和 .history。核对主配置、目录身份和实际客户端权限，确认归属后才可人工恢复、重载并复核。",
    smbManual:
      "保留 .check，用 testparm -sv 核对 shares.conf。磁盘内容不能证明 Samba 已重载。",
    nfsManual:
      "用 exportfs -s 对照 qishu.exports 和所有外部规则。未列出的变更无法核实。",
    file: "磁盘配置",
    applied: "符合恢复目标",
    previous: "符合操作前配置",
    unchecked: "未核实",
    conflict:
      "配置、身份、历史文件或授权发生变化，或存在冲突。请核对后重新预览。",
    invalid: "候选配置校验失败，未发布。",
    failed: "发布失败，核对配置文件、权限及可用空间。",
    unavailable: "无法读取配置历史。请核对服务和 Helper 后重试。",
  },
  en: {
    title: "Share configuration history",
    scope:
      "Each protocol keeps the last 20 versions including the current one. Times show when earlier configurations were archived. Restoring replaces all managed rules for that protocol and reloads the service. Directories, files, snapshots and other protocols stay unchanged. Checking SMB previous versions may wake disks.",
    read: "View {protocol} history",
    empty: "No previous versions.",
    loading: "Checking configuration and access…",
    compare: "Compare and preview restore",
    archived: "Archived",
    version: "Version",
    same: "This version matches the current configuration.",
    before: "Current · changed entries",
    after: "After restore · changed entries",
    none: "None",
    confirm:
      "Enter version {id} and your current panel administrator password within two minutes.",
    submit: "Confirm restore",
    smb: "Check current account names, group membership and directory permissions. Existing sessions may retain previous access. Previous versions may expose deleted files.",
    nfs: "Check client ranges and write access. no_root_squash preserves remote root privileges. With async, a failure can lose writes before they reach disk.",
    ok: "Configuration restored and service verified. Reconnect clients to check effective access.",
    restored: "Restore failed. Previous access was reinstated and verified.",
    unknown:
      "Outcome unknown. Stop editing and preserve the managed file, .previous and .history. Check the main configuration, directory identity and actual access. Verify ownership before manual recovery, reload and recheck.",
    smbManual:
      "Keep .check and verify shares.conf with testparm -sv. File contents cannot prove that Samba reloaded.",
    nfsManual:
      "Compare exportfs -s with qishu.exports and all external rules. Unlisted changes remain unverified.",
    file: "On disk",
    applied: "Matches restore target",
    previous: "Matches previous configuration",
    unchecked: "Unverified",
    conflict:
      "Configuration, identities, history or authorization changed or conflicted. Review and preview again.",
    invalid: "Candidate validation failed. Nothing published.",
    failed:
      "Publication failed. Check configuration files, permissions and free space.",
    unavailable:
      "Cannot read history. Check the service and Helper and try again.",
  },
};
