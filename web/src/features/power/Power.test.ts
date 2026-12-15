// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi, afterEach } from "vitest";
import { i18n } from "../../i18n";
import Power from "./Power.vue";
const original = i18n.global.locale.value;
afterEach(() => {
  vi.unstubAllGlobals();
  i18n.global.locale.value = original;
  document.documentElement.classList.remove("dark");
});
it.each(["zh-CN", "en"] as const)(
  "checks impact and never replays after disconnection (%s)",
  async (locale) => {
    i18n.global.locale.value = locale;
    document.documentElement.classList.toggle("dark", locale === "en");
    const calls: Record<string, unknown>[] = [];
    vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "token" } });
      const q = JSON.parse(String(init.body));
      calls.push(q);
      if (q.ticket) throw new Error();
      return Response.json({
        data:
          q.action === "status"
            ? {
                code: "status",
                host: "guest",
                last:
                  calls.length > 1
                    ? {
                        at: 1000,
                        action: "power_reboot",
                        result: "unknown",
                        evidence: "newBoot",
                      }
                    : undefined,
              }
            : {
                code: "preview",
                host: "guest",
                ticket: "single",
                boot: "boot",
                impact: { users: ["alice"], scan: null, tasks: [] },
              },
      });
    });
    const p = mount(Power, {
      props: { admin: true },
      global: { plugins: [i18n] },
    });
    expect(p.text()).toContain(i18n.global.t("powerLoading"));
    await flushPromises();
    await p.findAll("button")[1]!.trigger("click");
    await flushPromises();
    expect(p.text()).toContain("alice");
    expect(p.text()).toContain(i18n.global.t("unknown"));
    expect(p.text()).toContain(i18n.global.t("powerNone"));
    await p.get("form").trigger("submit");
    expect(calls).toHaveLength(2);
    await p.get("input[type=text]").setValue("guest");
    await p.get("input[type=password]").setValue("synthetic");
    await p.get("input[type=checkbox]").setValue(true);
    await p.get("form").trigger("submit");
    await flushPromises();
    expect(calls[2]).toMatchObject({
      action: "reboot",
      confirmTarget: "guest",
      ticket: "single",
      confirmed: true,
    });
    expect(p.get("[role=alert]").text()).toBe(i18n.global.t("unknown"));
    await p.setProps({ admin: false });
    expect(p.text()).not.toContain("guest");
    await p.setProps({ admin: true });
    await flushPromises();
    expect(p.text()).toContain(i18n.global.t("power_newBoot"));
    expect(calls.filter((q) => q.ticket)).toHaveLength(1);
    await p.findAll("button")[2]!.trigger("click");
    await flushPromises();
    await p.setProps({ admin: false });
    expect(p.text()).not.toContain("alice");
    expect(p.find("form").exists()).toBe(false);
    p.unmount();
  },
);
