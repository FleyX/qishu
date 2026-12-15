// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { i18n } from "./i18n";
import Home from "./Home.vue";

it("shows live metrics and only the current user's favorites", async () => {
  const client = new QueryClient();
  let username = "first";
  vi.stubGlobal("fetch", async (path: string) => {
    if (path === "/api/dashboard")
      return Response.json({ data: { username, items: [] } });
    if (path === "/api/tasks")
      return Response.json({
        data: {
          mode: "native",
          at: 900000,
          items: [],
          upcoming: [],
          partial: false,
        },
      });
    if (path === "/api/monitor")
      return Response.json({
        data: {
          mode: "native",
          host: "test-box",
          policy: { activeSeconds: 5, idleSeconds: 60 },
          sensors: [],
          cores: [],
          points: [
            {
              at: 900000,
              cpu: 25,
              network: { partial: false, devices: [] },
              disks: { partial: false, devices: [] },
            },
          ],
        },
      });
    if (path === "/api/environment")
      return Response.json({
        data: {
          mode: "native",
          system: "linux",
          privilege: "ordinary",
          stale: false,
          scannedAt: 1,
          resources: [],
        },
      });
    const link = {
      name: username,
      group: "Apps",
      icon: "grid",
      internal: "https://app.invalid/",
      external: "",
    };
    return Response.json({
      data: {
        mode: "internal",
        links: [
          { id: "a", link, favorite: true },
          { id: "b", link: { ...link, name: "hidden-app" }, favorite: false },
        ],
      },
    });
  });
  function home() {
    client.setQueryData(["session"], { username, role: "reader" });
    return mount(Home, {
      global: {
        stubs: { RouterLink: true },
        plugins: [[VueQueryPlugin, { queryClient: client }], i18n],
      },
    });
  }
  let page = home();
  try {
    await flushPromises();
    expect(page.text()).toContain("test-box");
    expect(page.text()).toContain(i18n.global.t("staleSample"));
    expect(page.text()).toContain(i18n.global.t("noUpcoming"));
    expect(page.text()).toContain("first");
    expect(page.text()).not.toContain("hidden-app");
    page.unmount();
    username = "second";
    page = home();
    expect(page.text()).not.toContain("first");
    await flushPromises();
    expect(page.text()).toContain("second");
    expect(page.text()).not.toContain("first");
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});

it("keeps hidden widgets unmounted and rejects stale account layouts", async () => {
  const client = new QueryClient();
  client.setQueryData(["session"], { username: "first", role: "reader" });
  let username = "first";
  let items = ["monitor", "tasks", "favorites"].map((id) => ({
    id,
    width: "half",
    visibility: "hidden",
  }));
  let reject = true;
  const fetch = vi.fn(async (path: string, init?: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "test" } });
    if (path !== "/api/dashboard") throw new Error(path);
    if (init?.method === "POST") {
      if (reject)
        return Response.json(
          { error: { code: "unavailable" } },
          { status: 503 },
        );
      items = JSON.parse(String(init.body)).items;
      return Response.json({ data: { status: "ok" } });
    }
    return Response.json({ data: { username, items } });
  });
  vi.stubGlobal("fetch", fetch);
  function home() {
    return mount(Home, {
      global: { plugins: [[VueQueryPlugin, { queryClient: client }], i18n] },
    });
  }
  let page = home();
  try {
    expect(page.text()).toContain(i18n.global.t("fetching"));
    await flushPromises();
    expect(page.text()).toContain(i18n.global.t("layoutEmpty"));
    expect(fetch).toHaveBeenCalledTimes(1);
    await page.get(".tools button").trigger("click");
    await page.findAll(".widget")[0]!.findAll("button")[1]!.trigger("click");
    await page.findAll(".widget")[0]!.findAll("button")[3]!.trigger("click");
    await page.get(".tools button:last-child").trigger("click");
    await flushPromises();
    expect(page.get('[role="alert"]').text()).toContain(
      i18n.global.t("layoutUnconfirmed"),
    );
    expect(items[0]?.id).toBe("monitor");
    reject = false;
    await page.get(".tools button:last-child").trigger("click");
    await flushPromises();
    expect(items[0]).toMatchObject({ id: "tasks", width: "full" });
    expect(items).toHaveLength(widgetIDs.length);
    expect(items.slice(3).every((row) => row.visibility === "hidden")).toBe(
      true,
    );
    page.unmount();
    page = home();
    await flushPromises();
    await page.get(".tools button").trigger("click");
    expect(page.findAll(".widget")[0]!.text()).toContain(
      i18n.global.t("upcoming"),
    );
    expect(
      page
        .findAll(".widget")[0]!
        .findAll("button")[3]!
        .attributes("aria-pressed"),
    ).toBe("true");
    await page.findAll(".widget")[0]!.trigger("dragstart");
    await page.findAll(".widget")[2]!.trigger("drop");
    await page.findAll(".widget")[2]!.trigger("dragstart");
    await page.get(".targets span:first-child").trigger("drop");
    await page.get(".tools button:last-child").trigger("click");
    await flushPromises();
    expect(items[2]).toMatchObject({ id: "tasks", width: "half" });
    page.unmount();
    username = "second";
    page = home();
    await flushPromises();
    expect(page.get('[role="alert"]').text()).toContain(
      i18n.global.t("forbidden"),
    );
    expect(page.find(".dashboard").exists()).toBe(false);
    expect(
      fetch.mock.calls.every(([path]) =>
        ["/api/dashboard", "/api/csrf"].includes(path),
      ),
    ).toBe(true);
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});

const widgetIDs = [
  "monitor",
  "tasks",
  "favorites",
  "network",
  "disks",
  "pools",
  "arc",
  "protection",
  "failures",
  "operations",
  "services",
  "inbox",
  "pages",
];
function widgetPage(
  role: string,
  shown: string[],
  respond: (path: string, init?: RequestInit) => Response | Promise<Response>,
) {
  const client = new QueryClient();
  client.setQueryData(["session"], { username: "test", role });
  const fetch = vi.fn(async (path: string, init?: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "test" } });
    if (path === "/api/dashboard" && init?.method === "POST")
      return Response.json({ data: { status: "ok" } });
    if (path === "/api/dashboard")
      return Response.json({
        data: {
          username: "test",
          items: widgetIDs.map((id) => ({
            id,
            width: "half",
            visibility: shown.includes(id) ? "shown" : "hidden",
          })),
        },
      });
    return respond(path, init);
  });
  vi.stubGlobal("fetch", fetch);
  const page = mount(Home, {
    global: {
      stubs: { RouterLink: true },
      plugins: [[VueQueryPlugin, { queryClient: client }], i18n],
    },
  });
  return {
    page,
    fetch,
    close() {
      page.unmount();
      client.clear();
      vi.unstubAllGlobals();
    },
  };
}

it("isolates denied widgets, keeps unknown readings and never requests wake", async () => {
  const { page, fetch, close } = widgetPage(
    "reader",
    ["arc", "operations", "disks", "pools", "pages"],
    (path) => {
      if (path === "/api/disks")
        return Response.json({
          data: {
            mode: "native",
            partial: false,
            items: [{ name: "demo", health: { power: "standby" } }],
          },
        });
      return Response.json({ error: { code: "unavailable" } }, { status: 503 });
    },
  );
  try {
    await flushPromises();
    expect(fetch.mock.calls.map(([path]) => path).sort()).toEqual([
      "/api/dashboard",
      "/api/disks",
      "/api/zfs/pools",
    ]);
    for (const id of ["arc", "operations"])
      expect(page.get(`[data-widget="${id}"]`).text()).toContain(
        i18n.global.t("forbidden"),
      );
    expect(page.text()).toContain(i18n.global.t("power_standby"));
    expect(page.text()).not.toContain("0 °C");
    expect(page.text()).toContain(i18n.global.t("scan_unavailable"));
    expect(page.find('[to="/operations"]').exists()).toBe(false);
  } finally {
    close();
  }
});

it("clears revoked data, cancels pending reads and keeps unrelated summaries", async () => {
  let denied = false;
  let pending: AbortSignal | null | undefined;
  const { page, close } = widgetPage(
    "admin",
    ["operations", "inbox", "network"],
    (path, init) => {
      if (path === "/api/network") {
        pending = init?.signal;
        return new Promise(() => {});
      }
      if (path === "/api/notifications")
        return Response.json({
          data: {
            unread: 1,
            items: [
              { id: 1, read: false, content: "alert-A" },
              { id: 2, read: true, content: "seen-B" },
            ],
          },
        });
      return denied
        ? Response.json({ error: { code: "forbidden" } }, { status: 403 })
        : Response.json({
            data: [{ id: "op-A", status: "running", result: "pending" }],
          });
    },
  );
  try {
    await flushPromises();
    expect(page.text()).toContain("op-A");
    expect(page.text()).not.toContain("seen-B");
    expect(page.get('[data-widget="network"]').text()).toContain(
      i18n.global.t("fetching"),
    );
    denied = true;
    await page.get('[data-widget="operations"] button').trigger("click");
    await flushPromises();
    expect(page.text()).not.toContain("op-A");
    expect(page.text()).toContain(i18n.global.t("forbidden"));
    expect(page.text()).toContain("alert-A");
    expect(pending?.aborted).toBe(false);
    await page.get(".tools button").trigger("click");
    await page
      .findAll(".widget")
      [widgetIDs.indexOf("network")]!.findAll("button")
      .at(-1)!
      .trigger("click");
    await page.get(".tools button:last-child").trigger("click");
    await flushPromises();
    expect(pending?.aborted).toBe(true);
    expect(page.find('[data-widget="network"]').exists()).toBe(false);
    expect(page.text()).toContain("alert-A");
  } finally {
    close();
  }
  expect(pending?.aborted).toBe(true);
});

it.each(["admin", "reader"])(
  "limits service alerts by role and withdraws them on disconnect (%s)",
  async (role) => {
    let status = 200;
    const { page, fetch, close } = widgetPage(role, ["services"], (path) =>
      path === "/api/services"
        ? Response.json({
            data: {
              code: "ok",
              units: [
                { name: "failed.service", active: "failed", sub: "failed" },
                { name: "idle.service", active: "inactive", sub: "dead" },
              ],
            },
          })
        : Response.json(
            status === 200
              ? { data: ["watch.service"] }
              : {
                  error: { code: status === 403 ? "forbidden" : "unavailable" },
                },
            { status },
          ),
    );
    try {
      await flushPromises();
      expect(page.text()).toContain("failed.service");
      expect(page.text()).not.toContain("idle.service");
      if (role === "reader") {
        expect(
          fetch.mock.calls.some(([path]) => path === "/api/dashboard/stopped"),
        ).toBe(false);
        expect(page.text()).toContain(i18n.global.t("widgetFailedOnly"));
        return;
      }
      expect(page.text()).toContain("watch.service");
      await page.setProps({ disconnected: true });
      expect(page.text()).not.toContain("watch.service");
      status = 503;
      await page.setProps({ disconnected: false });
      await flushPromises();
      expect(page.text()).toContain(i18n.global.t("widgetStopsUnavailable"));
      expect(page.text()).toContain("failed.service");
      status = 200;
      await page.get('[data-widget="services"] button').trigger("click");
      await flushPromises();
      expect(page.text()).toContain("watch.service");
      status = 403;
      await page.get('[data-widget="services"] button').trigger("click");
      await flushPromises();
      expect(page.text()).not.toContain("watch.service");
      expect(page.text()).toContain(i18n.global.t("forbidden"));
    } finally {
      close();
    }
  },
);
