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
