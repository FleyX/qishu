export const accountMessages = {
  "zh-CN": {
    panelNote:
      "面板账户与 Linux、Samba 身份独立。角色变更会撤销该账户的所有会话。",
    auditNote: "仅显示脱敏元数据。筛选限于本批记录（最多 50 条）。",
    detail: "审计详情",
    day: "本地日期",
    linuxNote: "Linux 与 Samba 密码独立。自动分配跳过经栖枢删除的保留编号。",
    ownership: "文件仍归原 UID 或 GID 所有。复用编号可能授予旧文件访问权。",
  },
  en: {
    panelNote:
      "Panel accounts are separate from Linux and Samba. Role changes end all sessions for the affected account.",
    auditNote:
      "Redacted metadata only. Filters apply to this batch of up to 50 events.",
    detail: "Audit details",
    day: "Local date",
    linuxNote:
      "Linux and Samba passwords are separate. Automatic allocation skips IDs retired by Qishu.",
    ownership:
      "Files keep their UID or GID. Reusing the ID may grant access to existing files.",
  },
};
export function accountFilter<T>(
  rows: readonly T[],
  key: string,
  label: string,
  read: (row: T) => string,
  display: (value: string) => string = (value) => value,
) {
  return {
    key,
    label,
    options: [...new Set(rows.map(read))]
      .filter(Boolean)
      .map((value) => ({ value, label: display(value) })),
    matches: (row: T, value: string) => read(row) === value,
  };
}
