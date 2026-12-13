// @vitest-environment jsdom
import { VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import Environment from "./Environment.vue";

it("distinguishes stale, empty and denied scans", async () => {
  const data = {
    mode: "native",
    system: "linux/test",
    privilege: "ordinary",
    helper: false,
    scannedAt: 1,
    stale: true,
    resources: [
      {
        name: "smb",
        state: "readonly",
        reason: "observed",
        count: 0,
        dependency: "smbd",
        installed: true,
      },
    ],
  };
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(Response.json({ data }))
    .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
    .mockResolvedValueOnce(
      Response.json({ data: { id: "scan-id" } }, { status: 202 }),
    )
    .mockResolvedValueOnce(
      Response.json({ data: { ...data, resources: [], stale: false } }),
    )
    .mockResolvedValueOnce(
      Response.json({ error: { code: "forbidden" } }, { status: 403 }),
    );
  vi.stubGlobal("fetch", fetch);
  const page = mount(Environment, {
    global: { stubs: { RouterLink: true }, plugins: [VueQueryPlugin, i18n] },
  });
  try {
    expect(page.text()).toContain("正在加载");
    await flushPromises();
    expect(page.findAll("button")).toHaveLength(1);
    expect(page.text()).toContain("已过期");
    expect(page.findAll("td")[1].text()).toBe("0");
    await page.setProps({ diagnostics: true });
    i18n.global.locale.value = "en";
    await flushPromises();
    expect(page.text()).toContain("Helper unavailable");
    await page.get("button").trigger("click");
    await flushPromises();
    expect(fetch).toHaveBeenLastCalledWith(
      "/api/environment",
      expect.objectContaining({
        method: "POST",
        headers: expect.objectContaining({ "X-CSRF-Token": "test" }),
      }),
    );
    expect(page.text()).toContain("scan-id");
    await page.findAll("button")[1].trigger("click");
    await flushPromises();
    expect(page.text()).toContain(i18n.global.t("empty"));
    await page.findAll("button")[1].trigger("click");
    await flushPromises();
    expect(page.get('[role="alert"]').text()).toContain(
      i18n.global.t("forbidden"),
    );
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
    i18n.global.locale.value = "zh-CN";
  }
});
