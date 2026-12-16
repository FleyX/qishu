// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Mounts from "./Mounts.vue";
it("separates boot and current state, cancels locally and requires a fresh preview after conflict", async () => {
  const sent: object[] = [];
  const item = {
    device: "sdb1",
    type: "xfs",
    current: "/srv/data",
    boot: "none",
    target: "",
    writable: true,
  };
  vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
    if (path === "/api/csrf")
      return Response.json({ data: { csrf: "synthetic" } });
    const q = JSON.parse(String(init.body));
    sent.push(q);
    if (q.confirmed)
      return Response.json(
        {
          error: {
            code: "fs_changed",
            mounts: {
              code: "changed",
              items: [{ ...item, boot: "external", writable: false }],
            },
          },
        },
        { status: 409 },
      );
    return Response.json({
      data: {
        items: [item],
        code: "ok",
        version: q.action === "list" ? undefined : "preview",
      },
    });
  });
  const page = mount(Mounts, {
    global: {
      plugins: [i18n, [VueQueryPlugin, { queryClient: new QueryClient() }]],
    },
  });
  const locale = i18n.global.locale.value;
  async function click(key: string) {
    await page
      .findAll("button")
      .find((b) => b.text() === i18n.global.t(key))!
      .trigger("click");
    await flushPromises();
  }
  try {
    await click("fs_list");
    expect(page.text()).toContain("/srv/data");
    expect(page.text()).toContain(i18n.global.t("fs_none"));
    await click("fs_unmount");
    expect(page.text()).toContain(i18n.global.t("fs_interrupt"));
    await click("cancel");
    expect(sent).toHaveLength(2);
    i18n.global.locale.value = "en";
    await flushPromises();
    await click("fs_unmount");
    await page.setProps({ readonly: true });
    expect(page.find('[role="alert"]').exists()).toBe(false);
    expect(page.find("article button").exists()).toBe(false);
    await page.setProps({ readonly: false });
    expect(page.find('[role="alert"]').exists()).toBe(false);
    await click("fs_unmount");
    await click("confirm");
    expect(sent.at(-1)).toEqual({
      action: "unmount",
      device: "sdb1",
      path: "/srv/data",
      confirmed: true,
      version: "preview",
    });
    expect(page.text()).toContain(i18n.global.t("fs_changed"));
    expect(page.text()).toContain(i18n.global.t("fs_external"));
    expect(page.find('[role="alert"]').exists()).toBe(false);
  } finally {
    page.unmount();
    i18n.global.locale.value = locale;
    vi.unstubAllGlobals();
  }
});
