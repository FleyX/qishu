// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Schedules from "./Schedules.vue";

it("requires fresh wake and root consent and keeps scope bound to the preview", async () => {
  const calls: Record<string, unknown>[] = [];
  const name = "qishu-snap_demo.timer";
  let listed = false;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path, init) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "token" } });
      if (path === "/api/tasks?schedules=true")
        return Response.json({
          data: {
            mode: "native",
            items: listed ? [{ name }] : [],
            partial: false,
          },
        });
      const b = JSON.parse(init.body);
      calls.push(b);
      if (b.action === "saveSchedule") {
        listed = true;
        return Response.json({ data: { code: "ok" } });
      }
      const scope = {
        retention: b.schedule?.retention,
        decisions: [
          { name: "tank@older", action: "delete", reason: "expired" },
          { name: "tank@base", action: "block", reason: "baseline" },
          { name: "tank@latest", action: "keep", reason: "recent" },
        ],
        dataset: "tank",
        start: "23:00",
        end: "02:00",
        recursive: true,
        poolId: "8",
        items: [{ dataset: "tank/child", id: "2" }],
      };
      if (b.action === "openSchedule")
        return Response.json({
          data: {
            draft: { name, calendar: "daily", revision: "current" },
            schedule: scope,
          },
        });
      return Response.json({
        data: {
          draft: b.draft,
          schedule: b.allowWake
            ? { ...scope, ticket: "bound" }
            : { ...b.schedule, ticket: "wake" },
          times: ["03:00"],
        },
      });
    }),
  );
  const client = new QueryClient();
  const w = mount(Schedules, {
    props: { admin: false },
    global: {
      plugins: [i18n, [VueQueryPlugin, { queryClient: client }]],
      stubs: { RouterLink: true },
    },
  });
  async function click(key: string) {
    const button = w
      .findAll("button")
      .find((b) => b.text() === (key === name ? key : i18n.global.t(key)));
    expect(button).toBeDefined();
    await button!.trigger("click");
    await flushPromises();
  }
  try {
    expect(fetch).not.toHaveBeenCalled();
    await w.setProps({ admin: true });
    await flushPromises();
    expect(w.text()).toContain(i18n.global.t("scheduleEmpty"));
    await w.findAll("input")[0].setValue("demo");
    await w.findAll("input")[1].setValue("tank");
    await w.findAll('input[type="checkbox"]').at(-1)!.setValue(true);
    expect(w.findAll('[role="spinbutton"]')).toHaveLength(7);
    await click("previewSchedule");
    await click("cancel");
    await click("previewSchedule");
    expect(calls[1].allowWake).toBeUndefined();
    await click("scrubAllow");
    expect(calls[2]).toMatchObject({ allowWake: true, version: "wake" });
    expect(w.text()).toContain("tank/child");
    expect(w.text()).toContain("03:00");
    expect(w.text()).toContain("tank@older");
    for (const key of ["delete", "baseline", "keep"])
      expect(w.text()).toContain(i18n.global.t("retention_" + key));
    await w.get('input[autocomplete="off"]:not(fieldset input)').setValue(name);
    await w.get('input[type="password"]').setValue("synthetic");
    await click("saveSchedule");
    expect(calls[3]).toMatchObject({
      version: "bound",
      confirmed: true,
      confirmName: name,
      schedule: {
        retention: { recent: 7, hours: 0 },
        poolId: "8",
        items: [{ dataset: "tank/child", id: "2" }],
      },
    });
    expect(calls[3].allowWake).toBeUndefined();
    await click(name);
    await click("previewSchedule");
    expect(calls[5]).toMatchObject({
      draft: { name, revision: "current", calendar: "daily" },
    });
    await w.setProps({ admin: false });
    expect(w.findAll("input")).toHaveLength(0);
  } finally {
    w.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});

it("keeps read errors distinct from empty, retries and discards a preview on Escape", async () => {
  const locale = i18n.global.locale.value;
  const client = new QueryClient();
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(
      Response.json({ error: { code: "unavailable" } }, { status: 503 }),
    )
    .mockResolvedValueOnce(
      Response.json({ data: { mode: "native", items: [], partial: false } }),
    )
    .mockResolvedValueOnce(Response.json({ data: { csrf: "token" } }))
    .mockResolvedValueOnce(
      Response.json({
        data: {
          draft: { name: "qishu-snap_demo.timer" },
          schedule: { ticket: "one" },
        },
      }),
    )
    .mockResolvedValueOnce(
      Response.json({ data: { mode: "native", items: [], partial: false } }),
    );
  vi.stubGlobal("fetch", fetch);
  const w = mount(Schedules, {
    attachTo: document.body,
    props: { admin: true },
    global: {
      plugins: [i18n, [VueQueryPlugin, { queryClient: client }]],
      stubs: { RouterLink: true },
    },
  });
  try {
    expect(w.get("section").attributes("aria-busy")).toBe("true");
    await flushPromises();
    expect(w.get('[role="alert"]').text()).toBe(i18n.global.t("unavailable"));
    expect(w.text()).not.toContain(i18n.global.t("scheduleEmpty"));
    i18n.global.locale.value = "en";
    document.documentElement.classList.add("dark");
    const retry = w.get("button");
    retry.element.focus();
    expect(document.activeElement).toBe(retry.element);
    await retry.trigger("click");
    await flushPromises();
    expect(w.text()).toContain("No snapshot schedule timers found");
    await w.findAll("input")[0].setValue("demo");
    await w.findAll("input")[1].setValue("tank");
    await w
      .findAll("button")
      .find((b) => b.text() === "Preview snapshot schedule")!
      .trigger("click");
    await flushPromises();
    expect(w.get('[role="alert"]').text()).toContain("tank");
    await w.findAll("button").at(-1)!.trigger("keydown", { key: "Escape" });
    await flushPromises();
    expect(w.find('[role="alert"]').exists()).toBe(false);
    expect(fetch).toHaveBeenCalledTimes(5);
  } finally {
    document.documentElement.classList.remove("dark");
    i18n.global.locale.value = locale;
    w.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});
