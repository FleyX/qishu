// @vitest-environment jsdom
import { VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { afterEach, expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import Notifications from "./Notifications.vue";
afterEach(() => {
  vi.unstubAllGlobals();
  i18n.global.locale.value = "zh-CN";
});
function setup(admin: boolean) {
  return mount(Notifications, {
    attachTo: document.body,
    props: { admin },
    global: { plugins: [VueQueryPlugin, i18n] },
  });
}
it.each([false, true])(
  "refreshes the selected item and respects focus movement (move: %s)",
  async (move) => {
    let read = false;
    const fetch = vi.fn(async (path: string, init?: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "test" } });
      if (init?.method === "POST") {
        expect(init.headers).toMatchObject({ "X-CSRF-Token": "test" });
        expect(JSON.parse(String(init.body))).toEqual({ id: 7 });
        read = true;
        return Response.json({ data: { status: "ok" } });
      }
      return Response.json({
        data: {
          unread: read ? 0 : 1,
          items: [{ id: 7, content: "status", createdAt: 1, read }],
        },
      });
    });
    vi.stubGlobal("fetch", fetch);
    const page = setup(false);
    expect(page.text()).toContain("正在加载");
    await flushPromises();
    expect(page.text()).toContain("未读 1 条");
    const button = page.get<HTMLButtonElement>("tbody button");
    button.element.focus();
    const cell = button.element.closest("td");
    const other = document.createElement("button");
    document.body.append(other);
    await button.trigger("click");
    expect(document.activeElement).toBe(cell);
    if (move) other.focus();
    await flushPromises();
    expect(document.activeElement).toBe(move ? other : cell);
    other.remove();
    expect(page.text()).toContain("未读 0 条");
    expect(page.text()).toContain("已读");
    expect(
      fetch.mock.calls.some(
        ([path]) =>
          path.includes("deliveries") ||
          path.includes("channels") ||
          path.includes("alerts"),
      ),
    ).toBe(false);
    page.unmount();
  },
);
it("separates denied, empty and unavailable states and clears delivery details", async () => {
  let denied = false;
  vi.stubGlobal("fetch", async (path: string) => {
    if (path.includes("channels"))
      return denied
        ? Response.json({ error: { code: "forbidden" } }, { status: 403 })
        : Response.json({
            data: [{ id: 17, kind: "webhook", enabled: false }],
          });
    if (path.includes("deliveries"))
      return denied
        ? Response.json({ error: { code: "forbidden" } }, { status: 403 })
        : Response.json({
            data: [
              {
                id: 2,
                createdAt: 1,
                channel: "smtp",
                instance: 9,
                test: true,
                result: "failed",
                reason: "timeout",
              },
              {
                id: 1,
                createdAt: 1,
                channel: "webhook",
                instance: 17,
                test: true,
                result: "suppressed",
                reason: "unavailable",
              },
            ],
          });
    return denied
      ? Response.json({ data: { items: [], unread: 0 } })
      : Response.json({ error: { code: "unavailable" } }, { status: 503 });
  });
  const page = setup(true);
  await flushPromises();
  expect(page.text()).toContain("发送超时");
  expect(page.text()).toContain("模拟模式下未发送");
  expect(page.text()).toContain("Webhook #17");
  expect(page.text()).toContain("邮件 #9 定向试发");
  expect(page.text()).toContain("账户服务不可用");
  expect(page.text()).not.toContain("暂无记录");
  denied = true;
  for (const button of page.findAll("button"))
    if (button.text() === "刷新") await button.trigger("click");
  await flushPromises();
  expect(page.text()).toContain("访问被拒绝");
  expect(page.text()).not.toContain("发送超时");
  expect(page.text()).not.toContain("Webhook #17");
  expect(page.text()).toContain("暂无记录");
  i18n.global.locale.value = "en";
  await page.setProps({ admin: false });
  expect(page.text()).toContain("No records");
  expect(page.text()).not.toContain("Delivery history");
  page.unmount();
});
it("shows alert suppression and clears the policy on permission loss", async () => {
  const rule = { enabled: false, level: "warning", threshold: 90, seconds: 60 };
  const route = {
    inbox: true,
    smtp: false,
    webhook: false,
    wecom: false,
    dingtalk: false,
    feishu: false,
    telegram: false,
    bark: false,
  };
  let denied = false;
  vi.stubGlobal("fetch", async (path: string) => {
    if (path.endsWith("/alerts"))
      return denied
        ? Response.json({ error: { code: "forbidden" } }, { status: 403 })
        : Response.json({
            data: {
              revision: 1,
              services: { "demo.service": "watch" },
              recovery: true,
              start: "",
              end: "",
              bypass: false,
              rules: Object.fromEntries(
                [
                  "cpu",
                  "memory",
                  "load",
                  "temperature",
                  "task",
                  "collection",
                  "smart",
                  "protection",
                  "service",
                ].map((k) => [k, rule]),
              ),
              routes: { info: route, warning: route, critical: route },
            },
          });
    if (path.endsWith("/deliveries"))
      return Response.json({
        data: [
          {
            id: 1,
            createdAt: 1,
            channel: "inbox",
            result: "suppressed",
            reason: "",
            suppression: "quiet",
            summary: "[warning] load",
          },
          {
            id: 2,
            createdAt: 1,
            channel: "webhook",
            result: "pending",
            reason: "",
            instance: 2,
          },
          {
            id: 3,
            createdAt: 1,
            channel: "smtp",
            result: "unknown",
            reason: "",
            instance: 3,
          },
        ],
      });
    return Response.json({
      data: path.endsWith("/channels") ? [] : { items: [], unread: 0 },
    });
  });
  const page = setup(true);
  expect(page.find("textarea").exists()).toBe(false);
  await page.get(".edit-policy").trigger("click");
  await flushPromises();
  await flushPromises();
  for (const kind of [
    "企业微信机器人",
    "钉钉机器人",
    "飞书机器人",
    "Telegram Bot",
    "Bark",
  ]) {
    expect(page.text()).toContain("新增渠道 · " + kind);
    expect(
      page.findAll("fieldset label").filter((label) => label.text() === kind),
    ).toHaveLength(3);
  }
  expect(page.text()).toContain("免打扰时段");
  expect(page.text()).toContain("[warning] load");
  expect(page.text()).toContain("等待结果");
  expect(page.text()).toContain("未知");
  expect(page.findAll("fieldset select")).toHaveLength(9);
  expect(page.find("textarea").element.value).toBe("demo.service");
  await page.findAll("textarea")[1]!.setValue("demo.service");
  await page.find("form:has(textarea)").trigger("submit");
  expect(page.text()).toContain("不能重复");
  const smart = page
    .findAll(".rule")
    .find((r) => r.text().includes("SMART 健康异常"))!;
  expect(smart.find('input[type="number"]').exists()).toBe(false);
  expect(smart.text()).toContain("不会自动唤醒磁盘");
  denied = true;
  await page
    .findAll("button")
    .find((b) => b.text() === "放弃修改并重新加载")!
    .trigger("click");
  await flushPromises();
  expect(page.find("fieldset").exists()).toBe(false);
  expect(page.find(".edit-policy").exists()).toBe(false);
  expect(page.text()).toContain("访问被拒绝");
  page.unmount();
});

it("localizes backup failures without interpreting other content", async () => {
  vi.stubGlobal("fetch", async () =>
    Response.json({
      data: {
        unread: 1,
        items: [
          {
            id: 3,
            content: "backup_schedule_failed",
            createdAt: 3,
            read: false,
          },
          { id: 2, content: "backup_create_failed", createdAt: 2, read: true },
          { id: 1, content: "backup_create", createdAt: 1, read: true },
        ],
      },
    }),
  );
  const page = setup(false);
  await flushPromises();
  expect(page.text()).toContain("定时面板备份");
  expect(page.text()).toContain("手动面板备份");
  i18n.global.locale.value = "en";
  await flushPromises();
  expect(page.text()).toContain("Scheduled panel backup");
  expect(page.text()).toContain("Manual panel backup");
  expect(page.text()).toContain("backup_create");
  page.unmount();
});

it("combines local inbox filters and keeps focus when a read row disappears", async () => {
  let read = false;
  const fetch = vi.fn(async (path: string, init?: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "test" } });
    if (init?.method === "POST") {
      read = true;
      return Response.json({ data: { status: "ok" } });
    }
    return Response.json({
      data: {
        unread: read ? 1 : 2,
        items: [
          {
            id: 3,
            createdAt: 3,
            read,
            content: "[warning] cpu 恢复 / recovered",
          },
          {
            id: 2,
            createdAt: 2,
            read: false,
            content: "[critical] cpu 异常 / alert (99.00)",
          },
          { id: 1, createdAt: 1, read: true, content: "cpu" },
        ],
      },
    });
  });
  vi.stubGlobal("fetch", fetch);
  const page = setup(false);
  await flushPromises();
  expect(page.get("tbody").text()).toContain("恢复通知");
  expect(page.get("tbody").text()).toContain("普通通知");
  expect(page.get("tbody").text()).toContain("告警通知");
  await page.get('input[type="search"]').setValue("CPU");
  const [status, kind, level] = page.findAll("select");
  await status!.setValue("unread");
  await kind!.setValue("recovered");
  await level!.setValue("warning");
  expect(fetch).toHaveBeenCalledTimes(1);
  expect(page.findAll("tbody tr")).toHaveLength(1);
  const button = page.get("tbody button");
  (button.element as HTMLElement).focus();
  await button.trigger("click");
  await flushPromises();
  expect(page.text()).toContain("没有匹配项");
  expect(document.activeElement).toBe(page.get("h2").element);
  page.unmount();
});
