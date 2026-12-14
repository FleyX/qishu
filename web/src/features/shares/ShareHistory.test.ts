// @vitest-environment jsdom
import { flushPromises, mount } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import ShareHistory from "./ShareHistory.vue";
import { messages } from "./history";

it.each(["zh-CN", "en"] as const)(
  "reviews both protocols and clears stale confirmations (%s)",
  async (locale) => {
    const previous = i18n.global.locale.value;
    i18n.global.locale.value = locale;
    document.documentElement.classList.toggle("dark", locale === "en");
    const calls: Record<string, unknown>[] = [];
    let forbidden = false;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (path: string, init: RequestInit) => {
        if (path === "/api/csrf")
          return Response.json({ data: { csrf: "test" } });
        const q = JSON.parse(String(init.body));
        calls.push(q);
        if (forbidden)
          return Response.json(
            { error: { code: "forbidden" } },
            { status: 403 },
          );
        if (q.action === "smbHistory")
          return Response.json({ data: { code: "preview", versions: [] } });
        if (q.action === "nfsHistory")
          return Response.json({
            data: {
              code: "preview",
              versions: [{ id: "2", at: 1700000000000 }],
            },
          });
        return Response.json({
          data: q.confirmed
            ? {
                code: "unknown",
                checks: [
                  {
                    path: "/srv/docs",
                    address: "192.0.2.3",
                    state: "previous",
                  },
                ],
              }
            : {
                code: "preview",
                before: "ro",
                after: "rw,async,no_root_squash",
                ticket: "test-ticket",
              },
        });
      }),
    );
    const page = mount(ShareHistory, {
      props: { disabled: false },
      global: {
        plugins: [i18n],
        stubs: { ElDialog: { template: "<div><slot/></div>" } },
      },
    });
    try {
      const t = messages[locale];
      await page.get("button").trigger("click");
      expect(page.text()).toContain(t.loading);
      await flushPromises();
      expect(page.text()).toContain(t.empty);
      await page.findAll("button")[1]!.trigger("click");
      await flushPromises();
      await page.get("td button").trigger("click");
      await flushPromises();
      expect(page.text()).toContain("rw,async,no_root_squash");
      const inputs = page.findAll("input");
      await inputs[0]!.setValue("1");
      await inputs[1]!.setValue("synthetic");
      await page.get("form").trigger("submit");
      expect(calls).toHaveLength(3);
      await inputs[0]!.setValue("2");
      await page.get("form").trigger("submit");
      await flushPromises();
      expect(calls[3]).toMatchObject({
        action: "nfsRestore",
        confirmed: true,
        confirmTarget: "2",
        ticket: "test-ticket",
        password: "synthetic",
        version: "2",
      });
      expect(page.text()).toContain(t.unknown);
      expect(page.text()).toContain("/srv/docs");
      expect(page.text()).toContain(t.previous);
      expect(page.find("input").exists()).toBe(false);
      expect(page.emitted("refresh")).toHaveLength(1);
      forbidden = true;
      await page.get("button").trigger("click");
      await flushPromises();
      expect(page.text()).toContain(i18n.global.t("forbidden"));
      expect(page.text()).not.toContain("/srv/docs");
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
      i18n.global.locale.value = previous;
      document.documentElement.classList.remove("dark");
    }
  },
);
