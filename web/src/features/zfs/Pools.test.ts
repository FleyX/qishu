// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Pools from "./Pools.vue";

it("shows topology and distinguishes unavailable, empty and failed reads", async () => {
  const snapshot = (available: boolean, items: unknown[] = []) =>
    Response.json({ data: { mode: "native", available, items } });
  const fetch = vi.fn().mockResolvedValueOnce(
    snapshot(true, [
      {
        name: "tank",
        state: "DEGRADED",
        capacity: 1024,
        allocated: 0,
        nodes: Array.from({ length: 101 }, (_, i) => ({
          position: "data.0." + i,
          kind: "disk",
          state: i ? "ONLINE" : "CANT_OPEN",
          disk: i ? "sda" : undefined,
          read: 0,
          checksum: 2,
        })),
      },
    ]),
  );
  vi.stubGlobal("fetch", fetch);
  const locale = i18n.global.locale.value;
  const client = new QueryClient();
  const page = mount(Pools, {
    global: { plugins: [i18n, [VueQueryPlugin, { queryClient: client }]] },
  });
  async function refresh(response: Response) {
    fetch.mockResolvedValueOnce(response);
    await page.get("button").trigger("click");
    await flushPromises();
  }
  try {
    expect(page.text()).toContain(i18n.global.t("fetching"));
    await flushPromises();
    await page.get("summary").trigger("click");
    expect(page.get("details").element.open).toBe(true);
    expect(page.text()).toContain("0 B / 1 KiB");
    expect(page.text()).toContain("未关联");
    expect(page.get("summary progress").attributes("value")).toBe("0");
    await page.get("input[type=search]").setValue(" SDA ");
    expect(page.get("summary").text()).toContain("DEGRADED");
    await page.get("select").setValue("DEGRADED");
    await page.get("input[type=search]").setValue("missing disk");
    expect(page.find("[data-search-target]").exists()).toBe(false);
    await page.get("input[type=search]").setValue("data.0.100");
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(page.text()).toContain("data.0.100");
    expect(page.get('[role="region"]').attributes("tabindex")).toBe("0");
    document.documentElement.classList.add("dark");
    i18n.global.locale.value = "en";
    await flushPromises();
    expect(page.text()).toContain("Checksum errors");
    await refresh(
      Response.json({ error: { code: "forbidden" } }, { status: 403 }),
    );
    expect(page.text()).not.toContain("tank");
    expect(page.text()).toContain(i18n.global.t("forbidden"));
    await refresh(snapshot(false));
    expect(page.text()).toContain(i18n.global.t("poolMissing"));
    await refresh(snapshot(true));
    expect(page.text()).toContain(i18n.global.t("poolEmpty"));
    await refresh(new Response(null, { status: 503 }));
    expect(page.text()).toContain(i18n.global.t("poolError"));
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
    document.documentElement.classList.remove("dark");
    i18n.global.locale.value = locale;
  }
});

it("loads monitoring only on demand and removes evidence on loss of admin access", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(
      Response.json({ data: { mode: "native", available: true, items: [] } }),
    );
  vi.stubGlobal("fetch", fetch);
  const client = new QueryClient();
  const page = mount(Pools, {
    props: { admin: true },
    global: { plugins: [i18n, [VueQueryPlugin, { queryClient: client }]] },
  });
  const snapshot = (arc: object, state: string, items: unknown[] = []) =>
    Response.json({ data: { arc, events: { state, items } } });
  const reload = async (r: Response) => {
    fetch.mockResolvedValueOnce(r);
    await page.get("details button").trigger("click");
    await flushPromises();
  };
  try {
    await flushPromises();
    expect(fetch).toHaveBeenCalledTimes(1);
    fetch.mockResolvedValueOnce(
      snapshot({ state: "partial", size: 0, hits: 0, misses: 0 }, "ok"),
    );
    page.get("details").element.open = true;
    await page.get("details").trigger("toggle");
    await flushPromises();
    expect(page.text()).toContain("0 B");
    expect(page.text()).toContain(i18n.global.t("eventsEmpty"));
    expect(page.text()).not.toContain("NaN");
    expect(page.text()).toContain(i18n.global.t("unknown"));
    await reload(snapshot({ state: "unavailable" }, "failed"));
    expect(page.text()).toContain(i18n.global.t("sourceUnavailable"));
    expect(page.text()).toContain(i18n.global.t("sourceFailed"));
    expect(page.text()).not.toContain(i18n.global.t("eventsEmpty"));
    await reload(
      Response.json({ error: { code: "forbidden" } }, { status: 403 }),
    );
    expect(page.text()).toContain(i18n.global.t("forbidden"));
    await reload(
      snapshot(
        { state: "ok", hits: 3, misses: 1, size: 512, target: 1024 },
        "partial",
        Array.from({ length: 200 }, (_, i) => ({
          at: 1730000000000 + i,
          class: "ereport.fs.zfs.io",
          pool: "tank",
          position: "data.0." + i,
        })),
      ),
    );
    expect(page.text()).toContain("75%");
    expect(page.text()).toContain("tank / data.0.199");
    expect(page.get('[role="region"]').attributes("tabindex")).toBe("0");
    await page.setProps({ admin: false });
    expect(page.text()).not.toContain("tank");
    expect(page.find("details").exists()).toBe(false);
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});

it("opens creation from an empty inventory and refuses occupied or unverified disks", async () => {
  const response = (data: object) => Response.json({ data });
  const disk = {
    name: "sda",
    identity: "known",
    state: "online",
    fingerprint: "a".repeat(64),
    nodes: [{ kind: "disk", mounts: [1], targets: [] }],
  };
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(
      response({ mode: "native", available: true, items: [] }),
    );
  vi.stubGlobal("fetch", fetch);
  const client = new QueryClient();
  const page = mount(Pools, {
    props: { admin: true },
    global: {
      plugins: [i18n, [VueQueryPlugin, { queryClient: client }]],
      stubs: { ElDrawer: { template: "<aside><slot/></aside>" } },
    },
  });
  try {
    await flushPromises();
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(page.find("aside").exists()).toBe(false);
    for (const partial of [true, false]) {
      fetch.mockResolvedValueOnce(
        response({ mode: "native", partial, items: [disk] }),
      );
      await page
        .findAll("button")
        .find((b) => b.text() === i18n.global.t("createPool"))!
        .trigger("click");
      await flushPromises();
      expect(page.get("aside").text()).toContain(
        i18n.global.t(partial ? "diskPartial" : "poolNoDisks"),
      );
      expect(page.find("aside input").exists()).toBe(false);
      if (partial) await page.get("aside button").trigger("click");
    }
    await page.setProps({ admin: false });
    expect(page.find("aside").exists()).toBe(false);
    expect(page.text()).not.toContain(i18n.global.t("createPool"));
    expect(fetch.mock.calls.map(([url]) => url)).toEqual([
      "/api/zfs/pools",
      "/api/disks",
      "/api/disks",
    ]);
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});
