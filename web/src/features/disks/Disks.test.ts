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
    expect(page.text()).not.toContain(i18n.global.t("createPool"));
    expect(page.text()).not.toContain(i18n.global.t("expandPool"));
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
    const beforeDisconnect = fetch.mock.calls.length;
    await page.setProps({ admin: false });
    expect(fetch.mock.calls).toHaveLength(beforeDisconnect);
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
    fetch
      .mockResolvedValueOnce(Response.json({ data: { csrf: "csrf" } }))
      .mockResolvedValueOnce(
        Response.json({ data: { code: "changed", ticket: "" } }),
      )
      .mockResolvedValueOnce(snapshot([row]));
    await button("diskCheck");
    expect(JSON.parse(fetch.mock.calls[2]![1].body)).toEqual({
      name: "sda",
      fingerprint: disk.fingerprint,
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
    const beforeDisconnect = fetch.mock.calls.length;
    await page.setProps({ admin: false });
    expect(fetch.mock.calls).toHaveLength(beforeDisconnect);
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

it("samples on entry and explicit refresh only, keeps failures local and stops on lost permission", async () => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/disks", component: Disks }],
  });
  await router.push("/disks");
  const client = new QueryClient();
  const rows = ["sda", "sdb", "nvme0n1"].map((name, index) => ({
    ...disk,
    name,
    fingerprint: String(index).repeat(64),
    health: {
      power: "active",
      powerAt: 100,
      last: { at: 200, state: "bad", celsius: 60 },
    },
  }));
  const checks: string[] = [];
  let deny = false;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      if (url === "/api/disks") return snapshot(rows);
      if (url === "/api/csrf") return Response.json({ data: { csrf: "test" } });
      const body = JSON.parse(String(init.body));
      checks.push(body.name);
      expect(Object.keys(body).sort()).toEqual(["fingerprint", "name"]);
      if (deny) return new Response(null, { status: 403 });
      return Response.json({
        data:
          body.name === "sdb"
            ? { code: "missing", ticket: "" }
            : {
                code: "ok",
                ticket: "",
                power: {
                  mode: body.name === "sda" ? "standby" : "unsupported",
                  at: 1000,
                },
                reading: { at: 2000, state: "good", celsius: 32 },
              },
      });
    }),
  );
  const page = mount(Disks, {
    props: { admin: true },
    global: {
      plugins: [router, i18n, [VueQueryPlugin, { queryClient: client }]],
    },
  });
  try {
    await flushPromises();
    expect(checks).toEqual(["sda", "sdb", "nvme0n1"]);
    const table = () => page.findAll(".disks tbody tr").map((r) => r.text());
    expect(table()[0]).toContain(i18n.global.t("power_standby"));
    expect(table()[0]).toContain("32 °C");
    expect(table()[1]).toContain(i18n.global.t("check_missing"));
    expect(table()[1]).toContain("60 °C");
    expect(table()[2]).toContain(i18n.global.t("power_unsupported"));
    await client.invalidateQueries({ queryKey: ["disks"] });
    await flushPromises();
    expect(checks).toHaveLength(3);
    expect(table()[0]).not.toContain("32 °C");
    const refresh = () => page.get(".disk-header button").trigger("click");
    await refresh();
    await flushPromises();
    expect(checks).toHaveLength(6);
    deny = true;
    await refresh();
    await flushPromises();
    expect(checks).toHaveLength(7);
    expect(page.text()).toContain(i18n.global.t("forbidden"));
    await page.setProps({ admin: false });
    await refresh();
    await flushPromises();
    expect(checks).toHaveLength(7);
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});

it("shows per-disk history without starting tests and drops it on denial", async () => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/disks", component: Disks }],
  });
  await router.push("/disks");
  const client = new QueryClient();
  const target = "a".repeat(64);
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(snapshot([]))
    .mockResolvedValueOnce(
      Response.json({
        data: {
          partial: true,
          items: [
            "startFailed",
            "failed",
            "sleeping",
            "inProgress",
            "unknown",
            "passed",
          ].map((state, i) => ({
            timer: "manual",
            target,
            run: String(i),
            at: 10,
            test: "short",
            state,
          })),
        },
      }),
    );
  vi.stubGlobal("fetch", fetch);
  const page = mount(Disks, {
    props: { admin: true },
    global: {
      plugins: [router, i18n, [VueQueryPlugin, { queryClient: client }]],
    },
  });
  try {
    await flushPromises();
    await page.findAll("nav button")[2].trigger("click");
    await flushPromises();
    expect(page.text()).toContain(target);
    expect(page.text()).toContain("启动失败");
    expect(page.text()).toContain("自检失败");
    expect(page.text()).toContain("跳过");
    expect(page.text()).toContain("记录不完整");
    expect(fetch.mock.calls.map((args) => args[0])).toEqual([
      "/api/disks",
      "/api/disks/history",
    ]);
    fetch.mockResolvedValueOnce(
      Response.json({ error: { code: "forbidden" } }, { status: 403 }),
    );
    await client.refetchQueries({ queryKey: ["smartHistory"] });
    await flushPromises();
    expect(page.text()).not.toContain(target);
    expect(page.find("nav").exists()).toBe(false);
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});
