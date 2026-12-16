export const settingsMessages = {
  "zh-CN": {
    policy: "登录与版本策略",
    access: "访问配置",
    rollback:
      "请在 120 秒内通过新路径确认，超时自动回退。若原路径仍不可用，请在本机保留诊断证据，通过命令行修复访问配置。",
    recovery: "仅本机停服恢复",
    verify:
      "恢复私钥由管理员离线保管，丢失后无法解密对应备份。样本解密和文件摘要检查均不能证明完整恢复成功。",
    reconcile:
      "在原主机停服并保留旧状态。核实备份来源、摘要、主机、版本和归档完整性。恢复后所有会话失效，请重新登录，核对系统资源和文件授权，逐项试发并启用通知渠道。",
    modified: "已修改",
  },
  en: {
    policy: "Sign-in and version policy",
    access: "Access configuration",
    rollback:
      "Confirm via the new route within 120 seconds. Timeout triggers rollback. If the old route remains unavailable, preserve diagnostic evidence and repair access locally from the command line.",
    recovery: "Local recovery with services stopped",
    verify:
      "Administrators must keep the recovery key offline. Losing it prevents decryption. Sample decryption and file digest checks cannot verify a full restore.",
    reconcile:
      "Stop services on the original host and preserve the previous state. Verify the source, digest, host, version and archive integrity. Recovery revokes all sessions. Sign in again, reconcile system resources and file permissions, then test and enable each notification channel.",
    modified: "Changed",
  },
};
