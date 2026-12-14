export const messages = {
  "zh-CN": {
    title: "受管 NFS 导出",
    scope:
      "默认只读、同步写入、映射客户端 root。实际访问仍受目录权限和数字 UID/GID 影响。修改仅限受管文件，重载会重新核对全部导出。",
    empty: "尚无受管导出",
    blocked: "无法核实导出，请检查服务和配置后重新预览。",
    exportCreate: "新增导出",
    exportUpdate: "修改导出",
    exportDelete: "移除导出",
    path: "共享目录绝对路径",
    clients: "客户端授权",
    address: "客户端 {n} · IP 或 CIDR",
    write: "读写",
    add: "添加客户端",
    remove: "移除",
    format:
      "使用已有目录和规范 IPv4、IPv6 地址或网段。禁止通配符、全网、重叠网段和嵌套导出。未选中时为 ro、sync、root_squash。",
    keep: "以下客户端将失去此导出。目录、文件和其他协议的共享保留。",
    rootRisk:
      "no_root_squash 允许远端 root 以本机 root 身份操作，可能绕过文件权限。",
    asyncRisk: "async 可在数据持久化前确认写入，断电可能丢失数据。",
    preview: "预览变更",
    apply: "确认变更",
    confirm: "请核对所有客户端，再于两分钟内输入 {path} 和当前面板管理员密码。",
    ok: "已核对实际导出及客户端参数。",
    invalid: "地址或客户端规则无效，请检查后重试。",
    conflict:
      "配置或目录发生变化、规则重叠、未修改内容或无法核实。请核对目录、外部配置与 exportfs -s，关闭后重新预览。",
    failed: "写入失败，请检查受管目录权限与剩余空间。",
    restored: "变更失败，原配置和实际导出已恢复并核实。",
    unknown:
      "结果未知。暂停写入，核对 /etc/exports、exports.d 下的 qishu.exports 与 qishu.exports.previous、exportfs -s 及客户端。核实归属和差异后再手动恢复并重载。",
    unavailable: "无法读取预览，请检查服务和网络。",
    check_applied: "符合本次目标",
    check_previous: "仍为原状态",
    check_unknown: "无法核实",
  },
  en: {
    title: "Managed NFS exports",
    scope:
      "Defaults are read-only, synchronous writes and root squashing. Directory permissions and numeric IDs still apply. Only the managed file changes. Reload checks all exports.",
    empty: "No managed exports",
    blocked:
      "Unable to verify exports. Check the service and configuration, then refresh.",
    exportCreate: "Add export",
    exportUpdate: "Edit export",
    exportDelete: "Remove export",
    path: "Absolute shared directory path",
    clients: "Client access",
    address: "Client {n} · IP or CIDR",
    write: "Read/write",
    add: "Add client",
    remove: "Remove",
    format:
      "Use an existing directory and canonical IPv4 or IPv6 addresses or networks. No wildcards, unrestricted networks, overlaps or nested exports. Unchecked options use ro, sync and root_squash.",
    keep: "These clients will lose this export. The directory, files and other protocols remain.",
    rootRisk:
      "no_root_squash lets remote root act as local root and potentially bypass file permissions.",
    asyncRisk:
      "async can acknowledge writes before persistence. Power loss can cause data loss.",
    preview: "Preview changes",
    apply: "Apply changes",
    confirm:
      "Review all clients, then enter {path} and your current panel administrator password within two minutes.",
    ok: "Verified live exports and client options.",
    invalid: "Check client addresses and rules before retrying.",
    conflict:
      "Configuration or directory changed, overlapping rules, no changes or verification failed. Check directories, external files and exportfs -s. Close and refresh the preview.",
    failed: "Write failed. Check permissions and available space.",
    restored:
      "Change failed. Original configuration and live exports restored and verified.",
    unknown:
      "Unknown outcome. Pause writes. Check /etc/exports, qishu.exports and qishu.exports.previous under exports.d, exportfs -s and clients. Verify ownership and differences before manual recovery and reload.",
    unavailable: "Preview unavailable. Check the network and service.",
    check_applied: "Matches intended state",
    check_previous: "Previous state",
    check_unknown: "Unverified",
  },
};
