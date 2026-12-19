// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import SmartPlans from "./SmartPlans.vue";
it.each([
  [409, "editor_conflict", "editor_conflict"],
  [401, "invalid_credentials", "wrong_current_password"],
] as const)(
  "clears credentials after %s without dropping the draft",
  async (status, code, notice) => {
    const name = "qishu-smart_home.timer",
      id = "a".repeat(64);
    const row = {
      name,
      owner: "managed",
      active: "active",
      boot: "enabled",
      rules: ["daily"],
      nextState: "known",
      next: 1893456000000,
    };
    const writes: unknown[] = [];
    vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
      const reply = (data: unknown) => Response.json({ data });
      if (path === "/api/tasks")
        return reply({
          items: [
            row,
            { ...row, name: "qishu-smart_other.timer", owner: "external" },
          ],
          partial: true,
        });
      if (path === "/api/disks/history")
        return reply({
          partial: false,
          items: ["failed", "sleeping", "started"]
            .map((state) => ({
              timer: name,
              run: "new",
              state,
              size: 3,
              at: 100,
            }))
            .concat([
              { timer: name, run: "old", state: "passed", size: 1, at: 1 },
            ]),
        });
      if (path.startsWith("/api/tasks/history"))
        return reply({ items: [{ result: "failed" }] });
      if (path === "/api/csrf") return reply({ csrf: "synthetic" });
      const body = JSON.parse(String(init?.body));
      if (body.action === "openSmart")
        return reply({
          code: "ok",
          draft: { name, calendar: "daily", revision: "base" },
          smart: { targets: [id], test: "long", parallel: false, skip: true },
        });
      writes.push(body);
      return Response.json({ error: { code } }, { status });
    });
    const client = new QueryClient();
    const page = mount(SmartPlans, {
      props: {
        disks: [
          {
            name: "sda",
            state: "online",
            identity: "known",
            fingerprint: id,
            nodes: [],
          },
        ],
      },
      global: { plugins: [i18n, [VueQueryPlugin, { queryClient: client }]] },
    });
    try {
      await flushPromises();
      expect(page.findAll("article")).toHaveLength(1);
      expect(page.text()).toContain("自检失败 × 1");
      expect(page.text()).toContain("跳过 · 休眠 × 1");
      expect(page.text()).not.toContain("通过 × 1");
      expect(page.find("form").exists()).toBe(false);
      expect(page.text()).toContain(
        new Date(row.next).toLocaleString(i18n.global.locale.value),
      );
      await page.get("article button").trigger("click");
      await flushPromises();
      const text = page.findAll("input[type=text]");
      await text.at(-1)!.setValue(name);
      const password = page.get("input[type=password]");
      await password.setValue("synthetic");
      await page.get("form").trigger("submit");
      await flushPromises();
      expect(page.emitted("denied")).toBeUndefined();
      expect(writes).toMatchObject([
        {
          action: "saveSmart",
          draft: { name, revision: "base" },
          smart: { targets: [id], test: "long", skip: true },
        },
      ]);
      expect((password.element as HTMLInputElement).value).toBe("");
      expect(page.get("form [role=alert]").text()).toBe(i18n.global.t(notice));
      expect(page.text()).not.toContain(i18n.global.t("editor_saved"));
    } finally {
      page.unmount();
      client.clear();
      vi.unstubAllGlobals();
    }
  },
);

it.each(["edit", "control", "pending"])(
  "revokes %s on inventory access loss",
  async (mode) => {
    const name = "qishu-smart_home.timer";
    const client = new QueryClient();
    let denied = false;
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const reply = (data: unknown) => Response.json({ data });
    vi.stubGlobal("fetch", async (path: string) => {
      if (path === "/api/tasks")
        return denied
          ? Response.json(
              {
                error: {
                  code: mode === "control" ? "unauthorized" : "forbidden",
                },
              },
              { status: mode === "control" ? 401 : 403 },
            )
          : reply({
              items: [
                {
                  name,
                  owner: "managed",
                  rules: ["daily"],
                  active: "active",
                  boot: "enabled",
                  nextState: "unknown",
                },
              ],
            });
      if (path === "/api/csrf") return reply({ csrf: "synthetic" });
      if (path.startsWith("/api/tasks/history")) return reply({ items: [] });
      if (mode === "pending") await gate;
      return reply({
        code: "ok",
        draft: { name, revision: "base", calendar: "daily" },
        control: { user: "root", dependencies: [] },
        smart: { targets: [], test: "short", skip: false, parallel: false },
      });
    });
    const page = mount(SmartPlans, {
      props: { disks: [] },
      global: {
        stubs: { RouterLink: true },
        plugins: [i18n, [VueQueryPlugin, { queryClient: client }]],
      },
    });
    try {
      await flushPromises();
      await page
        .findAll("article button")
        [mode === "control" ? 1 : 0].trigger("click");
      await flushPromises();
      if (mode === "control")
        await page
          .findAll("button")
          .find((b) => b.text() === i18n.global.t("control_run"))!
          .trigger("click");
      if (mode !== "pending")
        await page.get("input[type=password]").setValue("synthetic");
      denied = true;
      await client.refetchQueries({ queryKey: ["tasks"] });
      await flushPromises();
      release();
      await flushPromises();
      expect(page.emitted("denied")).toHaveLength(1);
      expect(page.find("section").exists()).toBe(false);
      expect(page.find("input").exists()).toBe(false);
    } finally {
      release();
      page.unmount();
      client.clear();
      vi.unstubAllGlobals();
    }
  },
);
