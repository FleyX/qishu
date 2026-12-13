// @vitest-environment jsdom
import { VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import Accounts from "./Accounts.vue";

it("hides the old table and confirmation on read denial", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(Response.json({ data: [] }))
    .mockResolvedValueOnce(
      Response.json({
        data: [{ id: 2, username: "guest", role: "reader", disabled: false }],
      }),
    )
    .mockResolvedValueOnce(
      Response.json({ error: { code: "forbidden" } }, { status: 403 }),
    );
  vi.stubGlobal("fetch", fetch);
  const page = mount(Accounts, { global: { plugins: [VueQueryPlugin, i18n] } });
  try {
    expect(page.text()).toContain("正在加载");
    await flushPromises();
    expect(page.text()).toContain("暂无记录");
    const refresh = () =>
      page
        .findAll("button")
        .find((b) => b.text() === "刷新")!
        .trigger("click");
    await refresh();
    await flushPromises();
    expect(page.text()).toContain("guest");
    await page.get("td button").trigger("click");
    await flushPromises();
    expect(page.text()).toContain("授予完整面板管理权限");
    await refresh();
    await flushPromises();
    expect(page.get('[role="alert"]').text()).toContain("拒绝");
    expect(page.text()).not.toContain("guest");
    expect(page.find("form").exists()).toBe(false);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
