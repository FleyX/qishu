// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { createMemoryHistory, createRouter } from "vue-router";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Disks from "./Disks.vue";
const disk = {
  name: "sda",
  model: "Demo",
  capacity: 1024 ** 4,
  state: "online",
  identity: "known",
  fingerprint: "admin-digest",
  nodes: [
    { name: "sda", kind: "disk", targets: ["dm-0"], mounts: [] },
    { name: "dm-0", kind: "logical", targets: [], mounts: [42] },
  ],
};
const snapshot = (items: (typeof disk)[], partial = false) =>
  Response.json({ data: { mode: "native", items, partial } });
it("keeps disk relationships separate from admin identity and drops stale results", async () => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/disks", component: Disks }],
  });
  await router.push("/disks");
  const client = new QueryClient();
  const fetch = vi.fn().mockResolvedValueOnce(snapshot([disk]));
  vi.stubGlobal("fetch", fetch);
  const page = mount(Disks, {
    props: { admin: true },
    global: {
      plugins: [router, i18n, [VueQueryPlugin, { queryClient: client }]],
    },
  });
  const locale = i18n.global.locale.value;
  async function reload(response: Response) {
    fetch.mockResolvedValueOnce(response);
    await client.invalidateQueries({ queryKey: ["disks"] });
    await flushPromises();
  }
  try {
    expect(page.text()).toContain(i18n.global.t("fetching"));
    await flushPromises();
    expect(page.get(".disks tbody tr").text()).toContain("1 TiB");
    await page.get("[data-search-target]").trigger("click");
    await flushPromises();
    expect(
      page.get("[data-search-target]").attributes("aria-expanded") === "true",
    ).toBe(true);
    expect(page.text()).toContain("admin-digest");
    expect(page.text()).toContain("dm-0");
    expect(page.text()).toContain("42");
    expect(page.text()).toContain("未匹配到直接挂载");
    i18n.global.locale.value = "en";
    document.documentElement.classList.add("dark");
    await reload(snapshot([{ ...disk, name: "sdb" }]));
    expect(page.text()).toContain("Whole disk");
    expect(page.text()).toContain("No direct mount matched");
    expect(
      page.get("[data-search-target]").attributes("aria-expanded") === "true",
    ).toBe(true);
    expect(page.text()).not.toContain("Device removed");
    for (const identity of ["missing", "conflict", "changed"]) {
      await reload(
        snapshot([{ ...disk, name: "sdb", identity, fingerprint: "" }]),
      );
      expect(page.text()).not.toContain("Device removed");
      expect(page.text()).toContain("Device identity could not be verified");
      expect(page.text()).not.toContain("admin-digest");
      await reload(snapshot([{ ...disk, name: "sdb" }]));
      expect(page.text()).not.toContain("Device removed");
    }
    await reload(
      snapshot([{ ...disk, name: "sdb", fingerprint: "new-digest" }]),
    );
    expect(page.text()).toContain("Device removed or replaced");
    expect(
      page.get("[data-search-target]").attributes("aria-expanded") === "true",
    ).toBe(false);
    await reload(snapshot([], true));
    expect(page.text()).not.toContain("Device removed");
    expect(page.text()).toContain("Device identity could not be verified");
    await reload(snapshot([disk]));
    await reload(snapshot([]));
    expect(page.text()).toContain("Device removed");
    expect(page.text()).toContain("No supported");
    await reload(snapshot([], true));
    expect(page.text()).not.toContain("No supported");
    expect(page.text()).toContain("incomplete");
    await reload(snapshot([disk]));
    fetch.mockResolvedValueOnce(snapshot([disk]));
    await page.setProps({ admin: false });
    await flushPromises();
    expect(page.text()).not.toContain("admin-digest");
    await reload(
      snapshot(
        Array.from({ length: 51 }, (_, i) => ({
          ...disk,
          name: "disk" + i,
          fingerprint: "",
        })),
      ),
    );
    expect(page.findAll("[data-search-target]")).toHaveLength(50);
    await router.push("/disks?page=2");
    await flushPromises();
    expect(page.get("[data-search-target]").text()).toContain("disk50");
    for (const status of [503, 403, 401]) {
      await reload(new Response(null, { status }));
      expect(page.find("[data-search-target]").exists()).toBe(false);
      expect(page.get('[role="alert"]').text()).toContain(
        i18n.global.t(
          status === 503
            ? "diskError"
            : status === 403
              ? "forbidden"
              : "unauthorized",
        ),
      );
    }
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
    i18n.global.locale.value = locale;
    document.documentElement.classList.remove("dark");
  }
});

it("cancels without executing and submits only the selected one-time ticket", async () => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/disks", component: Disks }],
  });
  await router.push("/disks");
  const client = new QueryClient();
  const row = {
    ...disk,
    health: {
      power: "suspended",
      last: {
        state: "bad",
        at: 1000,
        celsius: 0,
        test: { kind: "long", state: "running", progress: 0 },
      },
    },
  };
  const fetch = vi.fn().mockResolvedValueOnce(snapshot([row]));
  vi.stubGlobal("fetch", fetch);
  const page = mount(Disks, {
    props: { admin: true },
    global: {
      plugins: [router, i18n, [VueQueryPlugin, { queryClient: client }]],
    },
  });
  try {
    await flushPromises();
    await page.get("[data-search-target]").trigger("click");
    await flushPromises();
    expect(page.text()).toContain("0 °C");
    expect(page.text()).toContain(i18n.global.t("power_suspended"));
    expect(page.text()).toContain(i18n.global.t("smart_bad"));
    const button = async (key: string) => {
      await page
        .findAll("button")
        .find((b) => b.text() === i18n.global.t(key))!
        .trigger("click");
      await flushPromises();
    };
    for (const ticket of ["first", "second"]) {
      fetch
        .mockResolvedValueOnce(Response.json({ data: { csrf: "csrf" } }))
        .mockResolvedValueOnce(
          Response.json({ data: { code: "ready", ticket } }),
        );
      await button("diskCheck");
      expect(page.text()).toContain(
        i18n.global.t("diskImpact", { name: "sda" }),
      );
      if (ticket === "first") {
        await button("cancel");
        expect(fetch).toHaveBeenCalledTimes(3);
      }
    }
    fetch
      .mockResolvedValueOnce(Response.json({ data: { csrf: "csrf" } }))
      .mockResolvedValueOnce(
        Response.json({ data: { code: "changed", ticket: "" } }),
      )
      .mockResolvedValueOnce(snapshot([row]));
    await button("diskAllow");
    expect(JSON.parse(fetch.mock.calls[6]![1].body)).toEqual({
      name: "sda",
      fingerprint: disk.fingerprint,
      confirmed: true,
      ticket: "second",
    });
    expect(page.text()).toContain(i18n.global.t("check_changed"));
    expect(page.text()).toContain("0%");
    expect(page.text()).toContain(i18n.global.t("testState_running"));
    for (const [key, test] of [
      ["diskShort", "short"],
      ["diskLong", "long"],
    ] as const) {
      fetch
        .mockResolvedValueOnce(Response.json({ data: { csrf: "csrf" } }))
        .mockResolvedValueOnce(
          Response.json({ data: { code: "ready", ticket: test } }),
        );
      await button(key);
      expect(page.get('[role="alert"]').text()).toContain(
        i18n.global.t("test_" + test),
      );
      const count = fetch.mock.calls.length;
      if (test === "short") {
        await button("cancel");
        expect(fetch).toHaveBeenCalledTimes(count);
        continue;
      }
      fetch
        .mockResolvedValueOnce(Response.json({ data: { csrf: "csrf" } }))
        .mockRejectedValueOnce(new Error("offline"))
        .mockResolvedValueOnce(snapshot([row]));
      await button("diskAllow");
      expect(JSON.parse(fetch.mock.calls[count + 1]![1].body)).toMatchObject({
        confirmed: true,
        ticket: test,
        test,
      });
      expect(page.text()).toContain(i18n.global.t("check_unknown"));
      expect(fetch).toHaveBeenCalledTimes(count + 3);
    }
    fetch.mockResolvedValueOnce(snapshot([row]));
    await page.setProps({ admin: false });
    await flushPromises();
    expect(page.text()).not.toContain(i18n.global.t("diskCheck"));
    expect(page.text()).not.toContain(i18n.global.t("diskLong"));
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});

it("locates a historical reading, keeps unknown temperatures last and never probes while browsing", async () => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/disks", component: Disks }],
  });
  await router.push("/disks?device=sdd");
  const client = new QueryClient();
  const items = [undefined, 0, 50, 54].map((celsius, index) => ({
    ...disk,
    name: ["sda", "sdb", "sdc", "sdd"][index],
    fingerprint: "digest" + index,
    health: {
      power: index === 1 ? "standby" : "suspended",
      powerAt: 1000,
      last: { at: 1000, celsius, state: index === 2 ? "bad" : "good" },
    },
  }));
  const fetch = vi.fn().mockResolvedValueOnce(snapshot(items));
  vi.stubGlobal("fetch", fetch);
  const page = mount(Disks, {
    props: { admin: true },
    global: {
      plugins: [router, i18n, [VueQueryPlugin, { queryClient: client }]],
    },
  });
  try {
    await flushPromises();
    expect(page.get(".detail").text()).toContain("digest3");
    expect(page.get(".detail").text()).toContain(
      i18n.global.t("diskHistorical"),
    );
    expect(page.get(".detail").text()).not.toContain(
      i18n.global.t("initPreview"),
    );
    expect(page.text()).toContain(i18n.global.t("power_standby"));
    await page.get(".el-drawer__close-btn").trigger("click");
    await flushPromises();
    const names = () =>
      page.findAll("[data-search-target]").map((button) => button.text());
    const [status, smart, sort] = page.findAll("select");
    await sort.setValue("asc");
    expect(names()).toEqual(["sdb", "sdc", "sdd", "sda"]);
    await sort.setValue("desc");
    expect(names()).toEqual(["sdd", "sdc", "sdb", "sda"]);
    await status.setValue("hot");
    expect(names()).toEqual(["sdd", "sdc"]);
    await smart.setValue("bad");
    expect(names()).toEqual(["sdc"]);
    await page.get("[data-search-target]").trigger("click");
    await flushPromises();
    expect(page.get(".detail").text()).toContain("digest2");
    await page.get(".el-drawer__close-btn").trigger("click");
    await flushPromises();
    expect(names()).toEqual(["sdc"]);
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(fetch.mock.calls[0][0]).toBe("/api/disks");
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});
