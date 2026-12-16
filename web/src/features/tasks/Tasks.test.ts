// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { createMemoryHistory, createRouter } from "vue-router";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Editor from "./Editor.vue";
import History from "./History.vue";
import Tasks from "./Tasks.vue";
const row = {
  name: "demo.timer",
  owner: "external",
  active: "active",
  boot: "disabled",
  rules: ["OnCalendar=daily"],
  schedule: "known",
  nextState: "known",
  next: 2000,
};
async function setup(recent: boolean, role = "reader") {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/tasks", component: Tasks }],
  });
  await router.push("/tasks");
  const client = new QueryClient();
  client.setQueryData(["session"], { role });
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const response = (items: (typeof row)[], partial = false) =>
    Response.json({
      data: {
        mode: "native",
        at: 1000,
        items,
        upcoming: items.slice(0, 1),
        partial,
      },
    });
  fetch.mockResolvedValue(response([row]));
  const page = mount(Tasks, {
    props: { recent },
    global: {
      plugins: [router, i18n, [VueQueryPlugin, { queryClient: client }]],
    },
  });
  async function reload(res: Response) {
    fetch.mockResolvedValue(res);
    await client.invalidateQueries({ queryKey: ["tasks"] });
    await flushPromises();
  }
  return {
    page,
    fetch,
    router,
    reload,
    response,
    close() {
      page.unmount();
      client.clear();
      vi.unstubAllGlobals();
    },
  };
}
it("distinguishes upcoming, incomplete, empty, failed and revoked snapshots", async () => {
  const { page, reload, response, close } = await setup(true);
  try {
    await flushPromises();
    expect(page.get("a").attributes("href")).toBe("/tasks");
    expect(page.text()).toContain("demo.timer");
    await reload(response([]));
    expect(page.text()).toContain(i18n.global.t("noUpcoming"));
    await reload(response([], true));
    expect(page.text()).toContain(i18n.global.t("taskPartial"));
    expect(page.text()).not.toContain(i18n.global.t("noUpcoming"));
    await reload(new Response(null, { status: 503 }));
    expect(page.text()).toContain(i18n.global.t("taskError"));
    await reload(response([row]));
    await reload(new Response(null, { status: 403 }));
    expect(page.text()).not.toContain("demo.timer");
    expect(page.text()).toContain(i18n.global.t("forbidden"));
  } finally {
    close();
  }
});
it("paginates read-only timer fields and distinguishes gaps", async () => {
  const { page, reload, response, close } = await setup(false);
  try {
    await flushPromises();
    expect(page.text()).toContain("OnCalendar=daily");
    await reload(
      response(
        Array.from({ length: 51 }, (_, i) => ({
          ...row,
          name: i + ".timer",
          owner: "unknown",
          boot: "na",
          schedule: "failed",
          rules: [],
        })),
        true,
      ),
    );
    expect(page.findAll("tbody tr")).toHaveLength(50);
    for (const key of ["task_unknown", "task_na", "ioFailed"])
      expect(page.text()).toContain(i18n.global.t(key));
    await page.get(".pager select").setValue("2");
    await flushPromises();
    expect(page.text()).toContain("50.timer");
    expect(page.findAll("tbody tr")).toHaveLength(1);
  } finally {
    close();
  }
});

it.each(["tester", "", null])("handles editor accounts %j", async (account) => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/tasks", component: Tasks }],
  });
  await router.push("/tasks?editor=");
  const client = new QueryClient();
  client.setQueryData(["session"], { role: "admin" });
  let revoked = false;
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (path === "/api/csrf")
      return Response.json({ data: { csrf: "synthetic" } });
    if (path === "/api/tasks")
      return Response.json({
        data: { mode: "native", items: [], upcoming: [], at: 1, partial: true },
      });
    if (revoked)
      return Response.json({ error: { code: "forbidden" } }, { status: 403 });
    const body = JSON.parse(String(init?.body));
    expect(body.draft.script).toBe("");
    return Response.json({
      data: {
        code: "ok",
        users: account === null ? null : account ? [account] : [],
        zone: "UTC",
        times: ["2090-01-01"],
      },
    });
  });
  const page = mount(Tasks, {
    global: {
      plugins: [router, i18n, [VueQueryPlugin, { queryClient: client }]],
    },
  });
  try {
    await flushPromises();
    if (!account) {
      expect(page.text()).toContain(i18n.global.t("editor_identity"));
      const editor = page.getComponent(Editor);
      expect(editor.get("select").element.value).toBe("");
      expect(editor.find("input[type=password]").exists()).toBe(false);
      await editor.get("form").trigger("submit");
      await flushPromises();
      await editor.findAll("input[type=checkbox]").at(-1)!.setValue(true);
      expect(
        editor.findAll("button").at(-1)!.attributes("disabled"),
      ).toBeDefined();
      await editor.get("select").setValue("root");
      expect(editor.find("input[type=password]").exists()).toBe(true);
      return;
    }
    expect(page.text()).toContain(i18n.global.t("editor_groups"));
    expect(page.get("select").element.value).toBe("tester");
    expect(
      page
        .findAll("input[type=checkbox]")
        .every((c) => !(c.element as HTMLInputElement).checked),
    ).toBe(true);
    await page.get("textarea").setValue("synthetic-private");
    await page.get("form").trigger("submit");
    await flushPromises();
    expect(page.text()).toContain("2090-01-01");
    await page.findAll("select")[1]!.setValue("boot");
    expect(page.text()).not.toContain("2090-01-01");
    revoked = true;
    await page.get("form").trigger("submit");
    await flushPromises();
    expect(page.find("textarea").exists()).toBe(false);
    expect(page.text()).toContain(i18n.global.t("forbidden"));
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});

it.each(["admin", "reader"])(
  "keeps history separate from editor for %s",
  async (role) => {
    const { page, reload, response, close, fetch, router } = await setup(
      false,
      role,
    );
    try {
      await flushPromises();
      await reload(
        response([{ ...row, name: "qishu-demo.timer", owner: "managed" }, row]),
      );
      expect(
        page.find('a[href="/tasks?control=qishu-demo.timer"]').exists(),
      ).toBe(role === "admin");
      expect(page.find('a[href="/tasks?editor="]').exists()).toBe(
        role === "admin",
      );
      expect(
        page.find('a[href="/tasks?editor=qishu-demo.timer"]').exists(),
      ).toBe(role === "admin");
      expect(page.find('a[href="/tasks?editor=demo.timer"]').exists()).toBe(
        false,
      );
      for (const name of ["demo.timer", "qishu-demo.timer"])
        expect(page.get(`a[href="/tasks?timer=${name}"]`).text()).toBe(
          i18n.global.t("runHistory"),
        );
      fetch.mockImplementation(async () => new Response(null, { status: 503 }));
      await page
        .get('a[href="/tasks?timer=qishu-demo.timer"]')
        .trigger("click");
      await flushPromises();
      expect(page.getComponent(History).props("timer")).toBe(
        "qishu-demo.timer",
      );
      fetch.mockResolvedValue(
        response([{ ...row, name: "qishu-demo.timer", owner: "managed" }]),
      );
      await router.push("/tasks");
      await flushPromises();
      fetch.mockImplementation(async () => new Response(null, { status: 503 }));
      if (role === "admin") {
        await page
          .get('a[href="/tasks?editor=qishu-demo.timer"]')
          .trigger("click");
        await flushPromises();
        expect(page.getComponent(Editor).props("name")).toBe(
          "qishu-demo.timer",
        );
      } else {
        await router.push("/tasks?editor=qishu-demo.timer");
        expect(page.findComponent(Editor).exists()).toBe(false);
      }
    } finally {
      close();
    }
  },
);
it.each([[], ["tester"]].map((users) => ({ users })))(
  "protects root recovery with accounts $users",
  async ({ users }) => {
    const { page, fetch, router, close } = await setup(false, "admin");
    const name = "qishu-demo.timer",
      version = "r" + "b".repeat(64);
    const draft = {
      name,
      user: "root",
      script: "current",
      history: "r" + "a".repeat(64) + "," + version,
      retain: 20,
      calendar: "daily",
      boot: 0,
      reference: "",
      persistent: false,
      revision: "first",
    };
    try {
      await flushPromises();
      fetch.mockImplementation(async (path: string, init?: RequestInit) => {
        if (path === "/api/csrf")
          return Response.json({ data: { csrf: "synthetic" } });
        const q = JSON.parse(String(init?.body));
        expect(q.password).toBeUndefined();
        return Response.json({
          data: {
            code: "ok",
            users,
            times: ["2090"],
            zone: "UTC",
            draft:
              q.action === "compare" ? { ...draft, script: "previous" } : draft,
          },
        });
      });
      await router.push("/tasks?editor=" + name);
      await flushPromises();
      const editor = page.getComponent(Editor);
      await editor.get("form").trigger("submit");
      await flushPromises();
      await editor.findAll("select").at(-1)!.setValue(version);
      await flushPromises();
      expect(editor.findAll("pre").map((p) => p.text())).toEqual([
        "current",
        "previous",
      ]);
      await editor.get("input[type=password]").setValue("synthetic");
      if (users.length) await editor.get("select").setValue("tester");
      else await editor.get("textarea").setValue("edited");
      expect(editor.find("pre").exists()).toBe(false);
      expect(
        (editor.get("input[type=password]").element as HTMLInputElement).value,
      ).toBe("");
      expect(
        editor.findAll("button").at(-1)!.attributes("disabled"),
      ).toBeDefined();
    } finally {
      close();
    }
  },
);

it("translates the restore audit action", () => {
  for (const locale of ["zh-CN", "en"] as const)
    expect(i18n.global.te("restoreTask", locale)).toBe(true);
});
it("cancels deletion locally and clears control details on revocation", async () => {
  const { page, fetch, router, close } = await setup(false, "admin");
  try {
    await flushPromises();
    const actions: string[] = [];
    fetch.mockImplementation(async (path: string, init?: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "test" } });
      if (path !== "/api/tasks/editor")
        return new Response(null, { status: 503 });
      const body = JSON.parse(String(init?.body));
      actions.push(body.action);
      if (actions.length > 1)
        return Response.json({ error: { code: "forbidden" } }, { status: 403 });
      return Response.json({
        data: {
          code: "ok",
          draft: { revision: "base" },
          control: {
            user: "tester",
            enabled: false,
            running: false,
            invocation: "",
            dependencies: [],
          },
        },
      });
    });
    await router.push("/tasks?control=qishu-demo.timer");
    await flushPromises();
    async function click(k: string) {
      await page
        .findAll("button")
        .find((b) => b.text() === i18n.global.t(k))!
        .trigger("click");
      await flushPromises();
    }
    await click("control_delete");
    expect(page.text()).toContain(i18n.global.t("taskImpact_delete"));
    await click("cancel");
    expect(actions).toEqual(["inspect"]);
    await click("control_enable");
    await click("confirm");
    expect(actions).toEqual(["inspect", "enable"]);
    expect(page.text()).not.toContain("tester");
    expect(page.text()).toContain(i18n.global.t("forbidden"));
  } finally {
    close();
  }
});

it.each(["run", "enable"])(
  "reauthenticates root %s only for the confirmed target",
  async (action) => {
    const { page, fetch, router, close } = await setup(false, "admin");
    const name = "qishu-demo.timer";
    try {
      await flushPromises();
      const requests: Record<string, unknown>[] = [];
      fetch.mockImplementation(async (path: string, init?: RequestInit) => {
        if (path === "/api/csrf")
          return Response.json({ data: { csrf: "test" } });
        if (path !== "/api/tasks/editor")
          return new Response(null, { status: 503 });
        requests.push(JSON.parse(String(init?.body)));
        return Response.json({
          data: {
            code: "ok",
            draft: { revision: "base" },
            control: {
              user: "root",
              enabled: false,
              running: false,
              invocation: "",
              dependencies: [],
            },
          },
        });
      });
      await router.push("/tasks?control=" + name);
      await flushPromises();
      const button = (key: string) =>
        page.findAll("button").find((b) => b.text() === i18n.global.t(key))!;
      await button("control_" + action).trigger("click");
      await page.get("input[type=password]").setValue("synthetic");
      expect(button("confirm").attributes("disabled")).toBeDefined();
      await page.get("input[type=text]").setValue(name);
      await button("confirm").trigger("click");
      await flushPromises();
      expect(requests.map((q) => q.action)).toEqual([
        "inspect",
        action,
        "inspect",
      ]);
      expect(requests[1]).toMatchObject({
        confirmName: name,
        password: "synthetic",
        draft: { name, user: "" },
      });
      expect(requests[2]).not.toHaveProperty("password");
    } finally {
      close();
    }
  },
);

it.each([true, false])(
  "blocks deletion without locking execution controls (incomplete: %s)",
  async (incomplete) => {
    const { page, fetch, router, close } = await setup(false, "admin");
    try {
      await flushPromises();
      fetch.mockImplementation(async (path: string) =>
        path === "/api/csrf"
          ? Response.json({ data: { csrf: "test" } })
          : Response.json({
              data: {
                code: "ok",
                draft: { revision: "base" },
                control: {
                  user: "tester",
                  running: false,
                  enabled: false,
                  invocation: "",
                  dependencies: [],
                  upstreamIncomplete: incomplete,
                  upstream: incomplete ? [] : ["qishu-first.timer"],
                  downstream: incomplete ? "" : "qishu-last.timer",
                },
              },
            }),
      );
      await router.push("/tasks?control=qishu-middle.timer");
      await flushPromises();
      if (incomplete)
        expect(page.text()).toContain(i18n.global.t("upstreamIncomplete"));
      else {
        expect(page.text()).toContain("qishu-first.timer");
        expect(page.text()).toContain("qishu-last.timer");
      }
      const button = (key: string) =>
        page.findAll("button").find((b) => b.text() === i18n.global.t(key))!
          .element;
      expect(button("control_delete").disabled).toBe(true);
      expect(button("control_run").disabled).toBe(false);
    } finally {
      close();
    }
  },
);

it("previews one external timer and clears script data on revocation", async () => {
  const { page, router, fetch, reload, response, close } = await setup(
    false,
    "admin",
  );
  try {
    await flushPromises();
    expect(page.find('a[href*="import="]').exists()).toBe(true);
    const name = "qishu-import_test.timer";
    const imported = { ...row, name, owner: "managed", source: row.name };
    await reload(response([row, imported]));
    expect(page.text()).toContain(i18n.global.t("importDuplicate"));
    const actions: string[] = [];
    fetch.mockImplementation(async (path: string, init?: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "test" } });
      if (path !== "/api/tasks/editor") return response([row]);
      const body = JSON.parse(String(init?.body));
      actions.push(body.action);
      return Response.json({
        data: {
          code: "ok",
          draft: {
            name,
            user: "demo",
            source: row.name,
            script: "synthetic",
            reference: "/opt/demo.sh",
            revision: "base",
          },
          times: [],
        },
      });
    });
    await router.push("/tasks?import=demo.timer");
    await flushPromises();
    expect(page.get("pre").text()).toBe("synthetic");
    expect(page.get("input[type=checkbox]").element).toHaveProperty(
      "checked",
      false,
    );
    await reload(new Response(null, { status: 403 }));
    expect(page.text()).not.toContain("synthetic");
    expect(actions).toEqual(["previewImport"]);
  } finally {
    close();
  }
});

it.each([
  "stopNew",
  "restoreLink",
  "restoreOld",
  "verifyBoth",
  "offline",
  "invalid",
])("reports import recovery %s without stale states", async (recovery) => {
  const { page, router, fetch, response, close } = await setup(false, "admin");
  try {
    await flushPromises();
    fetch.mockImplementation(async (path: string, init?: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "test" } });
      if (path !== "/api/tasks/editor") return response([row]);
      const body = JSON.parse(String(init?.body));
      if (body.action === "previewImport")
        return Response.json({
          data: {
            code: "ok",
            draft: {
              name: "qishu-import_test_1.timer",
              source: row.name,
              user: "demo",
              revision: "base",
              script: "synthetic",
            },
            times: [],
          },
        });
      if (recovery === "offline") throw new Error();
      return Response.json(
        {
          error: {
            code: "editor_unknown",
            report: {
              stage: "startNew",
              recovery,
              original: { active: "inactive", boot: "disabled" },
              target: { active: "unknown", boot: "secret" },
            },
          },
        },
        { status: 503 },
      );
    });
    await router.push("/tasks?import=demo.timer");
    await flushPromises();
    await page.get("button").trigger("click");
    await flushPromises();
    const unknown = ["offline", "invalid"].includes(recovery);
    expect(page.text()).toContain(
      i18n.global.t(unknown ? "importIncomplete" : "recovery_" + recovery),
    );
    if (!unknown) {
      expect(page.text()).toContain(i18n.global.t("stage_startNew"));
      expect(page.text()).toContain(i18n.global.t("task_unknown"));
    }
    expect(page.text()).not.toContain("secret");
    expect(page.text()).not.toContain("synthetic");
    expect(page.text()).not.toContain("OnCalendar=daily");
  } finally {
    close();
  }
});

it("filters all loaded timers, preserving duplicate warnings and the history deep link", async () => {
  const { page, router, fetch, reload, response, close } = await setup(false);
  try {
    await flushPromises();
    const imported = {
      ...row,
      name: "qishu-copy.timer",
      owner: "managed",
      source: row.name,
      next: NaN,
    };
    await reload(
      response([
        row,
        ...Array.from({ length: 50 }, (_, i) => ({
          ...row,
          name: i + ".timer",
        })),
        imported,
      ]),
    );
    const count = fetch.mock.calls.length;
    await page.get("input[type=search]").setValue(" DEMO ");
    await page.get(".conditions select").setValue("managed");
    const target = page.get("tbody tr");
    expect(target.attributes("data-search-target")).toBe(imported.name);
    expect(target.text()).toContain(i18n.global.t("importDuplicate"));
    expect(target.text()).toContain(i18n.global.t("task_unknown"));
    expect(fetch.mock.calls.length).toBe(count);
    expect(router.currentRoute.value.fullPath).toBe("/tasks");
    expect(target.get("a").attributes("href")).toBe(
      "/tasks?timer=" + imported.name,
    );
    await router.push("/tasks?editor=");
    expect(page.get("[role=alert]").text()).toBe(i18n.global.t("forbidden"));
  } finally {
    close();
  }
});
