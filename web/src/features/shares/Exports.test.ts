// @vitest-environment jsdom
import { flushPromises, mount } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Exports from "./Exports.vue";
import { messages } from "./exports";

it.each(["zh-CN", "en"] as const)(
  "previews client rules and verifies the target before submitting (%s)",
  async (locale) => {
    const previous = i18n.global.locale.value;
    i18n.global.locale.value = locale;
    document.documentElement.classList.toggle("dark", locale === "en");
    const calls: Record<string, unknown>[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (path: string, init: RequestInit) => {
        if (path === "/api/csrf")
          return Response.json({ data: { csrf: "token" } });
        const q = JSON.parse(String(init.body));
        calls.push(q);
        return Response.json({
          data: q.confirmed
            ? {
                code: "unknown",
                checks: [{ address: "192.0.2.5", state: "applied" }],
              }
            : { code: "preview", ticket: "ticket" },
        });
      }),
    );
    const page = mount(Exports, {
      props: {
        data: {
          code: "preview",
          exportRevision: "version",
          exports: [],
          nfs: {
            state: "managed",
            entries: [],
            missing: [],
            service: "active",
          },
        },
        disabled: false,
      },
      global: {
        plugins: [i18n],
        stubs: { ElDialog: { template: "<div><slot/></div>" } },
      },
    });
    try {
      const m = messages[locale];
      expect(page.text()).toContain(m.empty);
      await page.get("button").trigger("click");
      await page.get("form input").setValue("/srv/data");
      await page.get("fieldset input").setValue("192.0.2.5");
      const boxes = page.findAll("input[type=checkbox]");
      expect(boxes.every((b) => !(b.element as HTMLInputElement).checked)).toBe(
        true,
      );
      await boxes[1]!.setValue(true);
      await boxes[2]!.setValue(true);
      expect(page.text()).toContain(m.asyncRisk);
      expect(page.text()).toContain(m.rootRisk);
      await page.get("form").trigger("submit");
      await flushPromises();
      expect(calls[0]).toMatchObject({
        action: "exportCreate",
        export: {
          version: "version",
          path: "/srv/data",
          clients: [
            {
              address: "192.0.2.5",
              async: true,
              noRootSquash: true,
              writable: false,
            },
          ],
        },
      });
      expect(page.get("fieldset").attributes("disabled")).toBeDefined();
      const inputs = page.findAll("form input");
      await inputs.at(-1)!.setValue("synthetic");
      await page.get("form").trigger("submit");
      expect(calls).toHaveLength(1);
      await inputs.at(-2)!.setValue("/srv/data");
      await page.get("form").trigger("submit");
      await flushPromises();
      expect(calls[1]).toMatchObject({
        ticket: "ticket",
        confirmed: true,
        confirmTarget: "/srv/data",
      });
      expect(page.find("input[type=password]").exists()).toBe(false);
      expect(page.text()).toContain(m.unknown);
      expect(page.text()).toContain(m.check_applied);
      expect(page.emitted("refresh")).toHaveLength(1);
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
      i18n.global.locale.value = previous;
      document.documentElement.classList.remove("dark");
    }
  },
);
