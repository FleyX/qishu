// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { VueQueryPlugin } from "@tanstack/vue-query";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Remotes from "./Remotes.vue";
it.each(["zh-CN", "en"])(
  "requires a fresh confirmation and clears state on revocation (%s)",
  async (locale) => {
    const calls: Record<string, unknown>[] = [];
    const item = {
      name: "demo",
      provider: "sftp",
      version: "v",
      external: false,
      tasks: ["copy.timer"],
    };
    vi.stubGlobal(
      "fetch",
      vi.fn(async (path: string, init: RequestInit) => {
        if (path === "/api/csrf")
          return Response.json({ data: { csrf: "test" } });
        const q = JSON.parse(String(init.body));
        calls.push(q);
        return Response.json({
          data:
            q.action === "list"
              ? {
                  code: "ok",
                  items: [
                    item,
                    {
                      ...item,
                      name: "outside",
                      provider: "external",
                      external: true,
                    },
                  ],
                }
              : {
                  code: "preview",
                  items: [item],
                  ticket: "one",
                  changes: { added: 3, overwritten: 2, deleted: 0 },
                },
        });
      }),
    );
    const original = i18n.global.locale.value;
    i18n.global.locale.value = locale as typeof original;
    const page = mount(Remotes, {
      props: { admin: false },
      global: {
        plugins: [VueQueryPlugin, i18n],
        stubs: {
          ElDialog: {
            template: '<div class="dialog"><slot/><slot name="footer"/></div>',
          },
        },
      },
    });
    try {
      await flushPromises();
      expect(calls).toHaveLength(0);
      await page.setProps({ admin: true });
      await flushPromises();
      expect(page.text()).toContain("copy.timer");
      const external = page.findAll("tbody tr")[1]!;
      expect(external.findAll("button")).toHaveLength(1);
      await external.get("button").trigger("click");
      expect(page.text()).toContain(i18n.global.t("cloudExternal"));
      await page.get(".dialog .el-button").trigger("click");
      await page.get("td button").trigger("click");
      await page.get(".dialog .el-button--primary").trigger("click");
      await flushPromises();
      expect(page.text()).toContain(i18n.global.t("remoteWake"));
      await page.get(".dialog button").trigger("click");
      expect(calls).toEqual([
        { action: "list" },
        { action: "test", name: "demo", version: "v" },
      ]);
      await page.findAll("td button")[1]!.trigger("click");
      const fields = page.findAll(".dialog .el-input input");
      await fields[0]!.setValue("/srv/qishu-sync/photos");
      await fields[1]!.setValue("album");
      await page.get(".dialog .el-button--primary").trigger("click");
      await flushPromises();
      expect(calls.at(-1)).toMatchObject({
        action: "transfer",
        mode: "copy",
        direction: "upload",
        allowWake: true,
      });
      expect(page.text()).toContain("/srv/qishu-sync/photos → demo:album");
      expect(
        page.get(".dialog .el-button--primary").attributes("disabled"),
      ).toBeDefined();
      const verify = page.findAll(".dialog input");
      await verify[0]!.setValue("demo:album");
      await verify[1]!.setValue("synthetic");
      expect(
        page.get(".dialog .el-button--primary").attributes("disabled"),
      ).toBeUndefined();
      await page.setProps({ admin: false });
      expect(page.text()).not.toContain("copy.timer");
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
      i18n.global.locale.value = original;
    }
  },
);
it("distinguishes loading, empty and failed reads", async () => {
  let count = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "test" } });
      return ++count === 1
        ? Response.json({ data: { code: "ok", items: [] } })
        : Response.json(
            { error: { code: "remote_unavailable" } },
            { status: 503 },
          );
    }),
  );
  const page = mount(Remotes, {
    props: { admin: true },
    global: { plugins: [VueQueryPlugin, i18n] },
  });
  try {
    expect(page.text()).toContain(i18n.global.t("remoteLoading"));
    await flushPromises();
    expect(page.text()).toContain(i18n.global.t("empty"));
    await page.get("button").trigger("click");
    await flushPromises();
    expect(page.text()).not.toContain(i18n.global.t("empty"));
    expect(page.get('[role="alert"]').text()).toContain(
      i18n.global.t("remote_unavailable"),
    );
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
