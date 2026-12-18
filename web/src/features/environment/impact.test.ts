// @vitest-environment jsdom
import { defineComponent, ref } from "vue";
import { useEvents } from "./events";
import { QueryClient, VueQueryPlugin, useQuery } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { createMemoryHistory, createRouter } from "vue-router";
import { afterEach, expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import DependencyNotice from "./DependencyNotice.vue";
import Disks from "../disks/Disks.vue";
import Packages from "../packages/Packages.vue";
import { pageFeatures } from "./impact";
import { softwareMessages } from "./softwareMessages";

afterEach(() => {
  vi.unstubAllGlobals();
  document.documentElement.classList.remove("dark");
  i18n.global.locale.value = "zh-CN";
});
function fixture(role = "admin", observation = false) {
  const client = new QueryClient();
  const session = { role, observation };
  client.setQueryData(["session"], session);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: "/disks", component: Disks },
      { path: "/packages", component: Packages },
    ],
  });
  const data = {
    mode: "native",
    system: "test",
    privilege: "ordinary",
    helper: true,
    scannedAt: Date.now(),
    stale: false,
    failed: false,
    resources: [
      { name: "rclone", state: "missing", installed: false, reason: "absent" },
    ],
    software: [
      {
        name: "systemd",
        category: "base",
        features: ["panel", "timers"],
        state: "missing",
      },
      {
        name: "smartmontools",
        category: "optional",
        features: ["smart", "temperature"],
        state: "missing",
      },
      {
        name: "rclone",
        category: "optional",
        features: ["cloud"],
        state: "missing",
      },
      ...[
        "apt",
        "python3",
        "python3-minimal",
        "python3-apt",
        "dpkg",
        "sqv",
        "debian-archive-keyring",
      ].map((name) => ({
        name,
        category: "optional",
        features: ["packages"],
        state: "ok",
      })),
    ],
  };
  const global: NonNullable<
    import("@vue/test-utils").MountingOptions<object>["global"]
  > = {
    plugins: [router, i18n, [VueQueryPlugin, { queryClient: client }]],
  };
  const refresh = async () => {
    await client.invalidateQueries({ queryKey: ["environment"] });
    await flushPromises();
  };
  return { data, router, global, refresh };
}
it("maps every inventory feature to a page", () => {
  expect(new Set(Object.values(pageFeatures).flat())).toEqual(
    new Set(Object.keys(softwareMessages.en.feature)),
  );
});
it.each(["reader", "observation", "admin"])(
  "isolates home alerts and refreshes impacted pages for %s",
  async (role) => {
    const { global, data, refresh } = fixture(
      role === "reader" ? role : "admin",
      role === "observation",
    );
    let denied = false;
    vi.stubGlobal("fetch", async () =>
      denied
        ? Response.json({ error: { code: "forbidden" } }, { status: 403 })
        : Response.json({ data }),
    );
    const page = mount(DependencyNotice, { props: { path: "/" }, global });
    try {
      expect(page.text()).toContain(i18n.global.t("fetching"));
      await flushPromises();
      expect(page.text()).toContain("systemd");
      expect(page.text()).not.toContain("smartmontools");
      data.software[0].state = "unknown";
      await refresh();
      expect(page.text()).not.toContain("systemd");
      await page.setProps({ path: "/disks" });
      expect(page.text()).toContain("无法执行 SMART");
      expect(page.find("button").exists()).toBe(role === "admin");
      await page.setProps({ disconnected: true });
      expect(page.find("button").exists()).toBe(false);
      await page.setProps({ disconnected: false });
      data.failed = true;
      await refresh();
      expect(page.text()).toContain("复扫失败");
      expect(page.find("button").exists()).toBe(false);
      data.failed = false;
      data.software[1].state = "ok";
      await refresh();
      expect(page.text()).not.toContain("smartmontools");
      await page.setProps({ path: "/cloud" });
      expect(page.text()).toContain("rclone");
      data.software[3].state = "broken";
      await refresh();
      expect(page.find("button").exists()).toBe(false);
      denied = true;
      await refresh();
      expect(page.text()).toContain(i18n.global.t("forbidden"));
      denied = false;
      data.software = [];
      await page.get("button").trigger("click");
      await flushPromises();
      expect(page.text()).toContain("证据不足");
    } finally {
      page.unmount();
    }
  },
);
it("opens only the requested preview and cancels without installation", async () => {
  const { global, data, router } = fixture();
  await router.push("/disks");
  document.documentElement.classList.add("dark");
  i18n.global.locale.value = "en";
  const calls: unknown[] = [];
  const plan = {
    id: "batch",
    status: "success",
    request: { action: "install", names: ["smart"] },
    target: "smartmontools:amd64=1",
    report: {
      updates: [],
      services: [],
      changes: [
        {
          name: "smartmontools:amd64",
          current: "",
          target: "1",
          download: 1,
          space: 2,
          kind: "regular",
        },
      ],
    },
  };
  vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
    if (path === "/api/environment") return Response.json({ data });
    if (path === "/api/csrf") return Response.json({ data: { csrf: "test" } });
    if (init.body) calls.push(JSON.parse(String(init.body)));
    return Response.json({ data: plan });
  });
  const page = mount(DependencyNotice, {
    attachTo: document.body,
    props: { path: "/disks" },
    global,
  });
  await flushPromises();
  const button = page.get("button");
  button.element.focus();
  expect(document.activeElement).toBe(button.element);
  expect(page.text()).toContain("SMART checks are unavailable");
  await button.trigger("click");
  await flushPromises();
  expect(router.currentRoute.value.path).toBe("/packages");
  page.unmount();
  const preview = mount(Packages, { global });
  try {
    await flushPromises();
    await preview.findAll("form button")[1].trigger("click");
    await flushPromises();
    expect(calls).toEqual([
      { action: "install", names: ["smart"] },
      { action: "cancel", names: ["batch"] },
    ]);
  } finally {
    preview.unmount();
  }
});
it("distinguishes missing readings, unsupported and unknown without probing", async () => {
  const { global, data, refresh, router } = fixture("reader");
  await router.push("/disks");
  const items = [undefined, "unsupported", "unknown"].map((state, i) => ({
    name: "sd" + i,
    state: "online",
    nodes: [],
    health: {
      power: "suspended",
      last: state ? { state, at: Date.now() } : undefined,
    },
  }));
  const fetch = vi.fn(async (path: string) =>
    Response.json({
      data:
        path === "/api/environment"
          ? data
          : { mode: "native", partial: false, items },
    }),
  );
  vi.stubGlobal("fetch", fetch);
  const page = mount(Disks, { props: { admin: false }, global });
  try {
    await flushPromises();
    const rows = () => page.findAll(".disks tbody tr").map((row) => row.text());
    expect(rows()[0]).not.toContain("暂无检测记录");
    data.software[1].state = "ok";
    await refresh();
    expect(rows()[0]).toContain("暂无检测记录");
    expect(rows()[0]).toContain("盘片状态未知");
    expect(rows()[1]).toContain("设备不支持 SMART");
    expect(rows()[2]).not.toContain("暂无检测记录");
    data.failed = true;
    await refresh();
    expect(rows()[0]).not.toContain("暂无检测记录");
    expect(
      fetch.mock.calls.every(([path]) =>
        ["/api/environment", "/api/disks"].includes(path),
      ),
    ).toBe(true);
  } finally {
    page.unmount();
  }
});

it("refreshes the active inventory on a published scan and retains partial failures", async () => {
  const { data, global } = fixture();
  const streams: Stream[] = [];
  class Stream {
    onmessage!: (event: { data: string }) => Promise<void>;
    close = vi.fn();
    constructor() {
      streams.push(this);
    }
  }
  vi.stubGlobal("EventSource", Stream);
  vi.stubGlobal("fetch", async () => Response.json({ data }));
  const list = vi.fn(async () => []);
  const page = mount(
    defineComponent({
      components: { DependencyNotice },
      setup() {
        useEvents(ref({ username: "owner", role: "admin" }));
        useQuery({ queryKey: ["remotes", true], queryFn: list });
      },
      template: '<DependencyNotice path="/cloud"/>',
    }),
    { global },
  );
  try {
    await flushPromises();
    expect(page.text()).toContain("rclone");
    expect(list).toHaveBeenCalledTimes(1);
    data.software[2].state = "ok";
    data.software[4].features.push("cloud");
    data.software[4].state = "broken";
    data.scannedAt++;
    await streams[0].onmessage({ data: "environment" });
    await flushPromises();
    expect(page.text()).not.toContain("rclone");
    expect(page.text()).toContain("python3");
    expect(list).toHaveBeenCalledTimes(2);
    data.failed = true;
    await streams[0].onmessage({ data: "environment" });
    await flushPromises();
    expect(page.text()).toContain("复扫失败");
    expect(list).toHaveBeenCalledTimes(2);
  } finally {
    page.unmount();
  }
});
