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
