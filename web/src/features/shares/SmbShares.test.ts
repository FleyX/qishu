// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import SmbShares from "./SmbShares.vue";
import { messages } from "./messages";
it.each(["en", "zh-CN"] as const)(
  "previews, locks the draft and confirms the same share (%s)",
  async (locale) => {
    const old = i18n.global.locale.value;
    i18n.global.locale.value = locale;
    document.documentElement.classList.toggle("dark", locale === "en");
    const requests: Record<string, unknown>[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (path: string, init: RequestInit) => {
        if (path === "/api/csrf")
          return Response.json({ data: { csrf: "test" } });
        requests.push(JSON.parse(String(init.body)));
        return Response.json({
          data:
            requests.length === 1
              ? {
                  code: "invalid",
                  shadowCheck: { state: "empty", count: 0, skipped: 0 },
                }
              : requests.length === 2
                ? {
                    code: "preview",
                    ticket: "proof",
                    shadowCheck: {
                      state: "ready",
                      format: "utc",
                      count: 3,
                      skipped: 2,
                    },
                  }
                : { code: "restored" },
        });
      }),
    );
    const page = mount(SmbShares, {
      props: {
        data: {
          code: "preview",
          smb: {
            state: "managed",
            service: "active",
            entries: [],
            missing: [],
          },
          shares: [],
          shareRevision: "baseline",
        },
      },
      global: {
        plugins: [i18n],
        stubs: { ElDialog: { template: "<div><slot/></div>" } },
      },
    });
    try {
      expect(page.text()).toContain(messages[locale].none);
      await page.get("button").trigger("click");
      const inputs = page.findAll(".fields input");
      await inputs[0]!.setValue("docs");
      await inputs[1]!.setValue("/srv/docs");
      await inputs[5]!.setValue("alice +family");
      const shadow = page.findAll("input[type=checkbox]").at(-1)!;
      await shadow.setValue(true);
      await page.get("form").trigger("submit");
      await flushPromises();
      expect(page.get("[role=alert]").text()).toContain(
        messages[locale].shadow_empty,
      );
      expect(shadow.attributes("disabled")).toBeUndefined();
      await page.get("form").trigger("submit");
      await flushPromises();
      expect(requests[0]).toMatchObject({
        action: "shareCreate",
        share: {
          revision: "baseline",
          value: {
            name: "docs",
            shadow: "detect",
            readOnly: true,
            readers: "alice +family",
          },
        },
      });
      expect(page.get("[role=status]").text()).toContain("utc");
      expect(shadow.attributes("disabled")).toBeDefined();
      expect(requests[0]).not.toHaveProperty("password");
      expect(inputs[0]!.attributes("disabled")).toBeDefined();
      const confirm = page.findAll("form > label input:not([type=checkbox])");
      await confirm[0]!.setValue("other");
      await confirm[1]!.setValue("synthetic");
      await page.get("form").trigger("submit");
      expect(requests).toHaveLength(2);
      await confirm[0]!.setValue("docs");
      await page.get("form").trigger("submit");
      await flushPromises();
      expect(requests[2]).toMatchObject({
        ...requests[0],
        ticket: "proof",
        confirmTarget: "docs",
        confirmed: true,
      });
      expect(page.emitted("complete")).toEqual([["result_share_restored"]]);
      expect(page.find("form").exists()).toBe(false);
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
      i18n.global.locale.value = old;
      document.documentElement.classList.remove("dark");
    }
  },
);
