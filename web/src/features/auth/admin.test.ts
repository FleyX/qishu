// @vitest-environment jsdom
import { VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import Accounts from "./Accounts.vue";
import Audit from "./Audit.vue";
import { createRouter, createMemoryHistory } from "vue-router";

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
it("protects the only enabled administrator even with a second disabled admin", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      Response.json({
        data: [
          { id: 1, username: "owner", role: "admin", disabled: false },
          { id: 2, username: "other", role: "admin", disabled: true },
        ],
      }),
    ),
  );
  const page = mount(Accounts, { global: { plugins: [VueQueryPlugin, i18n] } });
  try {
    await flushPromises();
    expect(
      page.get('[data-search-target="other"]').find("button").exists(),
    ).toBe(true);
    await page.get("input[type=search]").setValue("OWNER");
    expect(page.findAll("tbody tr")).toHaveLength(1);
    expect(page.get("tbody").text()).toContain(i18n.global.t("last_admin"));
    expect(page.find("tbody button").exists()).toBe(false);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
it("filters loaded audit targets and removes open details on denied refresh", async () => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/audit", component: Audit }],
  });
  await router.push("/audit");
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockResolvedValueOnce(
        Response.json({
          data: ["first", "second"].map((target, id) => ({
            id,
            actor: "operator",
            createdAt: 100,
            action: "login",
            target,
            result: "failed",
          })),
        }),
      )
      .mockResolvedValueOnce(
        Response.json({ error: { code: "forbidden" } }, { status: 403 }),
      ),
  );
  const page = mount(Audit, {
    global: {
      plugins: [VueQueryPlugin, i18n, router],
      stubs: { ElDrawer: { template: "<div><slot/></div>" } },
    },
  });
  try {
    await flushPromises();
    await page.get("input[type=search]").setValue("second");
    expect(page.findAll("tbody tr")).toHaveLength(1);
    await page.get("tbody button").trigger("click");
    expect(page.get("dl").text()).toContain("operator");
    expect(page.get("dl").text()).toContain("second");
    await page.get(".account-tools button").trigger("click");
    await flushPromises();
    expect(page.get('[role="alert"]').text()).toContain(
      i18n.global.t("forbidden"),
    );
    expect(page.text()).not.toContain("operator");
    expect(page.find("dl").exists()).toBe(false);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
