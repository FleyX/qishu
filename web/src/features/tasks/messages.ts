export const taskMessages = {
  "zh-CN": {
    independent: "systemd 独立调度，停用面板后仍按计划执行。",
    limits: "执行边界",
    handoff:
      "停用 {source}，新建并启用 {target}。重新启用原调度可能导致重复执行。",
    localTime: "浏览器本地时间 · {zone}",
    latestRun: "最近一条执行记录",
    timerSearch: "定时器、原定时器或调度规则",
    historySearch: "按本地时间、结果或退出码搜索",
    byNext: "下次执行时间从早到晚",
    disabled: "不补执行",
    review: "核对调度",
    retries: "失败重试 {count} 次",
    single: "单次执行，不并发",
  },
  en: {
    independent: "systemd schedules continue to run when the panel is stopped.",
    limits: "Execution boundaries",
    handoff:
      "Disable {source}, then create and enable {target}. Re-enabling the original may duplicate runs.",
    localTime: "Browser local time · {zone}",
    latestRun: "Latest recorded run",
    timerSearch: "Timer, original timer or schedule rule",
    historySearch: "Local time, result or exit code",
    byNext: "Next run, earliest first",
    disabled: "No catch-up",
    review: "Review schedule",
    retries: "Retries · {count}",
    single: "One run at a time",
  },
};
