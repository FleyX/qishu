export function noticeText(content: string, t: (key: string) => string) {
  return content === "backup_schedule_failed" ||
    content === "backup_create_failed"
    ? t(content)
    : content;
}
