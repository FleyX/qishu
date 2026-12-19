// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Schedules from "./Schedules.vue";

it("requires root consent and keeps scope bound to the preview", async () => {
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
            items: listed ? [{ name, owner: "managed" }] : [],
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
          schedule: { ...scope, ticket: "bound" },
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
    expect(w.find(".el-drawer").exists()).toBe(false);
    await w
      .findAll("button")
      .find((b) => b.text() === i18n.global.t("scheduleCreate"))!
      .trigger("click");
    await flushPromises();
    await w.findAll("input")[0].setValue("demo");
    await w.findAll("input")[1].setValue("tank");
    await w.findAll('input[type="checkbox"]').at(-1)!.setValue(true);
    expect(w.findAll('[role="spinbutton"]')).toHaveLength(7);
    await click("previewSchedule");
    await click("cancel");
    expect(w.find("input").exists()).toBe(false);
    await click("scheduleCreate");
    await w.findAll("input")[0].setValue("demo");
    await w.findAll("input")[1].setValue("tank");
    await w.findAll('input[type="checkbox"]').at(-1)!.setValue(true);
    await click("previewSchedule");
    expect(calls[1].allowWake).toBeUndefined();
    expect(w.text()).toContain("tank/child");
    expect(w.text()).toContain("03:00");
    expect(w.text()).toContain("tank@older");
    for (const key of ["delete", "baseline", "keep"])
      expect(w.text()).toContain(i18n.global.t("retention_" + key));
    await w.get('input[autocomplete="off"]:not(fieldset input)').setValue(name);
    await w.get('input[type="password"]').setValue("synthetic");
    await click("saveSchedule");
    expect(calls[2]).toMatchObject({
      version: "bound",
      confirmed: true,
      confirmName: name,
      schedule: {
        retention: { recent: 7, hours: 0 },
        poolId: "8",
        items: [{ dataset: "tank/child", id: "2" }],
      },
    });
    expect(calls[2].allowWake).toBeUndefined();
    expect(w.text()).toContain(i18n.global.t("editor_saved"));
    await click("scheduleEdit");
    await click("previewSchedule");
    expect(calls[4]).toMatchObject({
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
          times: ["03:00"],
          schedule: { ticket: "one", items: [{ dataset: "tank", id: "2" }] },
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
    expect(w.find(".el-drawer").exists()).toBe(false);
    await w
      .findAll("button")
      .find((b) => b.text() === i18n.global.t("scheduleCreate"))!
      .trigger("click");
    await flushPromises();
    await w.findAll("input")[0].setValue("demo");
    await w.findAll("input")[1].setValue("tank");
    await w
      .findAll("button")
      .find((b) => b.text() === "Preview snapshot schedule")!
      .trigger("click");
    await flushPromises();
    expect(w.text()).toContain("tank · 2");
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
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

it("verifies a managed policy before toggling its existing timer and clears controls on denial", async () => {
  const name = "qishu-snap_night.timer";
  let enabled = false,
    denied = false;
  const actions: string[] = [];
  const client = new QueryClient();
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path, init) => {
      const ok = (data: object) => Response.json({ data });
      if (path === "/api/csrf") return ok({ csrf: "token" });
      if (path === "/api/tasks?schedules=true")
        return ok({
          mode: "native",
          partial: true,
          items: [
            { name, owner: "managed", boot: enabled ? "enabled" : "disabled" },
            { name: "qishu-snap_foreign.timer", owner: "external" },
          ],
        });
      const body = JSON.parse(init.body);
      actions.push(body.action);
      expect(body.draft.name).toBe(name);
      if (denied)
        return Response.json({ error: { code: "forbidden" } }, { status: 403 });
      if (body.action === "openSchedule")
        return ok({
          code: "ok",
          draft: { name, revision: "edit", calendar: "daily" },
          schedule: {
            dataset: "tank",
            recursive: false,
            start: "00:00",
            end: "24:00",
          },
        });
      if (body.action === "inspect")
        return ok({
          code: "ok",
          draft: { name, revision: "control" },
          control: { user: "root", dependencies: [], enabled },
        });
      expect(body).toMatchObject({
        confirmed: true,
        draft: { revision: "control" },
      });
      if (body.action === "enable")
        expect(body).toMatchObject({
          password: "synthetic",
          confirmName: name,
        });
      else expect(body.password).toBeUndefined();
      enabled = body.action === "enable";
      return ok({ code: "ok" });
    }),
  );
  const w = mount(Schedules, {
    props: { admin: true },
    global: {
      plugins: [i18n, [VueQueryPlugin, { queryClient: client }]],
      stubs: { RouterLink: true },
    },
  });
  const click = async (key: string) => {
    const matches = w
      .findAll("button")
      .filter((b) => b.text() === i18n.global.t(key));
    expect(matches).toHaveLength(1);
    await matches[0].trigger("click");
    await flushPromises();
  };
  try {
    await flushPromises();
    expect(w.text()).toContain(i18n.global.t("taskPartial"));
    await click("scheduleControl");
    await click("control_enable");
    expect(
      w.get(".el-dialog .el-button--primary").attributes("disabled"),
    ).toBeDefined();
    await w.get(".el-dialog input[type=text]").setValue(name);
    await w.get(".el-dialog input[type=password]").setValue("synthetic");
    await click("confirm");
    expect(w.text()).toContain(i18n.global.t("controlOn"));
    await click("control_disable");
    await click("confirm");
    expect(w.text()).toContain(i18n.global.t("controlOff"));
    expect(actions).toEqual([
      "openSchedule",
      "inspect",
      "enable",
      "inspect",
      "disable",
      "inspect",
    ]);
    await click("zvol_close");
    denied = true;
    await click("scheduleEdit");
    expect(w.text()).toContain(i18n.global.t("forbidden"));
    expect(w.find("table").exists()).toBe(false);
    expect(w.find("input").exists()).toBe(false);
  } finally {
    w.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});
