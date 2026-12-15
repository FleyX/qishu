export const externalKinds = [
  "webhook",
  "smtp",
  "wecom",
  "dingtalk",
  "feishu",
  "telegram",
  "bark",
] as const;
export const channelKinds = ["inbox", ...externalKinds] as const;
