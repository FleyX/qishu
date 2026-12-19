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
it.each([
  ["zh-CN", "offline"],
  ["en", "offline"],
  ["zh-CN", "unavailable"],
  ["en", "unavailable"],
] as const)(
  "checks impact and never replays after an uncertain response (%s, %s)",
  async (locale, failure) => {
    i18n.global.locale.value = locale;
    document.documentElement.classList.toggle("dark", locale === "en");
    const calls: Record<string, unknown>[] = [];
    vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "token" } });
      const q = JSON.parse(String(init.body));
      calls.push(q);
      if (q.ticket) {
        if (failure === "offline") throw new Error();
        return Response.json({ error: { code: failure } }, { status: 503 });
      }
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

it("binds a specific time and cancellation to the preview, clears plans on denial", async () => {
  const at = Math.floor(new Date("2090-06-01T12:30").getTime() / 1000);
  const plan = {
    id: "a".repeat(64),
    at,
    source: "qishu",
    action: "poweroff",
    state: "pending",
  };
  let pending = false,
    denied = false;
  const calls: Record<string, unknown>[] = [];
  vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "token" } });
    const q = JSON.parse(String(init.body));
    calls.push(q);
    if (denied)
      return Response.json({ error: { code: "forbidden" } }, { status: 403 });
    if (q.action === "status")
      return Response.json({
        data: {
          code: "status",
          host: "guest",
          plan: pending ? plan : undefined,
          external: pending
            ? {
                source: "logind",
                action: "reboot",
                at: at + 60,
                state: "pending",
              }
            : undefined,
        },
      });
    if (q.ticket) {
      pending = true;
      return Response.json({ data: { code: "scheduled", plan } });
    }
    return Response.json({
      data: {
        code: "preview",
        plan,
        host: "guest",
        boot: "boot",
        ticket: "once",
        impact: { tasks: [] },
      },
    });
  });
  const p = mount(Power, {
    props: { admin: true },
    global: { plugins: [i18n] },
  });
  await flushPromises();
  expect(p.find("input").exists()).toBe(false);
  await p.get("fieldset button").trigger("click");
  await flushPromises();
  await p.get('input[value="time"]').setValue(true);
  await p.get('input[type="datetime-local"]').setValue("2090-06-01T12:30");
  await p.findAll(".el-dialog fieldset button")[1]!.trigger("click");
  await flushPromises();
  expect(calls[1]).toMatchObject({ action: "schedulePoweroff", at });
  expect(p.get("form").text()).toContain(
    Intl.DateTimeFormat().resolvedOptions().timeZone,
  );
  await p.get("input[type=text]").setValue("guest");
  await p.get("input[type=password]").setValue("synthetic");
  await p.get("input[type=checkbox]").setValue(true);
  await p.get("form").trigger("submit");
  await flushPromises();
  expect(calls[2]).toMatchObject({
    action: "schedulePoweroff",
    at,
    ticket: "once",
  });
  await p.get("fieldset button").trigger("click");
  await flushPromises();
  expect(calls[4]).toMatchObject({ action: "cancelPlan", planId: plan.id });
  expect(p.text()).toContain("systemd-logind");
  expect(p.get("form").text()).toContain(i18n.global.t("powerCancelRisk"));
  expect(p.get("form").text()).toContain(plan.id);
  expect(
    p.get("form button[type=submit]").attributes("disabled"),
  ).toBeDefined();
  denied = true;
  await p.findAll("button")[0]!.trigger("click");
  await flushPromises();
  expect(p.text()).not.toContain("guest");
  expect(p.find("form").exists()).toBe(false);
  p.unmount();
});

it.each(["zh-CN", "en"] as const)(
  "shows external plans read-only (%s)",
  async (locale) => {
    i18n.global.locale.value = locale;
    vi.stubGlobal("fetch", async (path: string) =>
      path === "/api/csrf"
        ? Response.json({ data: { csrf: "token" } })
        : Response.json({
            data: {
              code: "status",
              host: "guest",
              external: {
                source: "logind",
                action: "reboot",
                at: 1900000000,
                state: "pending",
              },
            },
          }),
    );
    const p = mount(Power, {
      props: { admin: true },
      global: { plugins: [i18n] },
    });
    await flushPromises();
    expect(p.text()).toContain("systemd-logind");
    expect(p.text()).toContain(locale === "en" ? "original tool" : "原工具");
    expect(p.find("fieldset button").exists()).toBe(false);
    p.unmount();
  },
);
