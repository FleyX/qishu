// @vitest-environment jsdom
import { VueQueryPlugin, QueryClient } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import Overview from "./Overview.vue";
import Sampling from "./Sampling.vue";

it.each([401, 403])("advances, recovers and stops after %i", async (status) => {
  vi.useFakeTimers({ toFake: ["Date", "setInterval", "clearInterval"] });
  const client = new QueryClient();
  client.setQueryData(["session"], { username: "test", role: "reader" });
  const live = {
    mode: "native",
    host: "box",
    policy: {
      retentionDays: 365,
      historyDisabled: false,
      activeSeconds: 5,
      idleSeconds: 60,
    },
    sensors: [
      { name: "cpu0", state: "ok", at: 900000, celsius: 0 },
      { name: "sda", state: "sleeping", at: 900000 },
      { name: "cpu1", state: "failed" },
      { name: "cpu3", state: "ok", at: 900000, celsius: 99, alarm: true },
    ],
    kernel: "6.test",
    uptime: 3601,
    cores: [{ name: "cpu2", usage: 0 }],
    memory: {
      total: 8192,
      available: 3072,
      cached: 1024,
      swapUsed: 0,
      swapTotal: 0,
    },
  };
  const network = {
    partial: false,
    total: [123, 456],
    devices: [
      { id: "n1", name: "eth0", failed: false, rates: [100, 400] },
      { id: "n2", name: "eth1", failed: false, rates: [23, 56] },
    ],
  };
  const disks = {
    partial: true,
    total: [2048, 0],
    devices: [
      {
        id: "d1",
        name: "sda",
        failed: false,
        rates: [2048, 0],
        capacity: 1073741824,
      },
      { id: "d2", name: "sdb", failed: true },
    ],
  };
  const first = {
    network,
    disks,
    at: 900000,
    cpu: 25,
    used: 62.5,
    load: [0, 1, 2],
  };
  const monitor = vi
    .fn()
    .mockResolvedValueOnce(Response.json({ data: { ...live, points: [] } }))
    .mockResolvedValueOnce(
      Response.json({ data: { ...live, points: [first] } }),
    )
    .mockRejectedValueOnce(new Error())
    .mockResolvedValueOnce(
      Response.json({
        data: {
          ...live,
          policy: {
            retentionDays: 365,
            historyDisabled: false,
            activeSeconds: 10,
            idleSeconds: 120,
          },
          points: [
            first,
            {
              ...first,
              at: 925000,
              cpu: 50,
              network: { partial: false, devices: [] },
            },
          ],
        },
      }),
    )
    .mockResolvedValueOnce(
      Response.json({ error: { code: "denied" } }, { status }),
    );
  vi.stubGlobal("fetch", (url: string) =>
    url === "/api/monitor"
      ? monitor()
      : Promise.resolve(
          Response.json({
            data: {
              mode: "native",
              system: "linux",
              privilege: "ordinary",
              stale: true,
              scannedAt: Date.now(),
              failed: false,
              software: [],
              resources: [
                { name: "smb", state: "unavailable", reason: "unreadable" },
              ],
            },
          }),
        ),
  );
  const page = mount(Overview, {
    attachTo: document.body,
    global: { plugins: [[VueQueryPlugin, { queryClient: client }], i18n] },
  });
  async function tick() {
    await vi.advanceTimersByTimeAsync(5000);
    await flushPromises();
  }
  try {
    expect(page.text()).toContain(i18n.global.t("fetching"));
    await flushPromises();
    expect(page.text()).toContain(i18n.global.t("empty"));
    await tick();
    expect(page.text()).toContain("需关注 SMB");
    expect(page.text()).toContain("数据不完整");
    expect(page.text()).toContain("25%");
    expect(page.text()).toContain("0 °C");
    expect(page.text()).toContain("运行时电源已挂起，磁盘温度未知");
    expect(page.text()).toContain("电源状态上次采样");
    expect(page.text()).toContain("cpu3 达到临界温度");
    expect(page.text()).not.toContain("采样策略");
    expect(page.text()).toContain("5 MiB");
    expect(page.text()).toContain("1 GiB");
    const [, net, disk] = page.findAll("select");
    (net.element as HTMLElement).focus();
    expect(document.activeElement).toBe(net.element);
    expect(page.text()).toContain("123 B/s");
    await net.setValue("n1");
    expect(page.text()).toContain("100 B/s");
    await net.setValue("n2");
    expect(page.text()).not.toContain("100 B/s");
    expect(page.text()).toContain("56 B/s");
    await disk.setValue("d2");
    expect(page.text()).toContain("读取失败");
    expect(page.text()).not.toContain("2 KiB/s");
    await disk.setValue("d1");
    expect(page.text()).toContain("2 KiB/s");
    expect(page.text()).toContain("0 B/s");
    expect(page.text()).toContain("56 B/s");
    const summary = page.get("summary").element as HTMLElement;
    summary.focus();
    expect(document.activeElement).toBe(summary);
    summary.click();
    expect(page.get("details").element.open).toBe(true);
    expect(page.text()).toContain("cpu2 · 0%");
    await tick();
    expect(page.text()).toContain(i18n.global.t("monitorError"));
    vi.setSystemTime(Date.now() + 12000);
    await vi.advanceTimersByTimeAsync(1000);
    expect(page.text()).toContain("监控数据已过期");
    i18n.global.locale.value = "en";
    document.documentElement.classList.add("dark");
    await tick();
    expect(page.text()).toContain("Logical CPUs");
    expect(page.text()).toContain(
      "Runtime power suspended, disk temperature unknown",
    );
    expect(page.text()).toContain("Power state last sampled");
    expect(page.text()).toContain("Device offline");
    expect(
      page
        .findAll(".io article")[0]
        .findAll("b")
        .map((b) => b.text()),
    ).toEqual(["Unknown", "Unknown"]);
    expect(page.text()).toContain("Disk I/O");
    expect(page.text()).toContain("50%");
    expect(
      page.findAll("svg[tabindex] path")[1].attributes("d")?.match(/M/g),
    ).toHaveLength(2);
    await tick();
    expect(page.text()).toContain("box");
    await tick();
    expect(page.text()).not.toContain("box");
    expect(page.text()).toContain(
      i18n.global.t(status === 401 ? "unauthorized" : "forbidden"),
    );
    if (status === 401) expect(client.getQueryData(["session"])).toBeNull();
    await tick();
    expect(monitor).toHaveBeenCalledTimes(5);
  } finally {
    page.unmount();
    client.clear();
    document.documentElement.classList.remove("dark");
    i18n.global.locale.value = "zh-CN";
    vi.useRealTimers();
    vi.unstubAllGlobals();
  }
});

it("edits sampling with a stable baseline and reports rejection", async () => {
  const client = new QueryClient();
  const policy = {
    retentionDays: 365,
    historyDisabled: false,
    activeSeconds: 5,
    idleSeconds: 60,
  };
  const fetch = vi
    .fn()
    .mockImplementation(async (url: string) =>
      url === "/api/csrf"
        ? Response.json({ data: { csrf: "test" } })
        : Response.json({ error: { code: "forbidden" } }, { status: 403 }),
    );
  vi.stubGlobal("fetch", fetch);
  const page = mount(Sampling, {
    attachTo: document.body,
    props: { policy },
    global: { plugins: [[VueQueryPlugin, { queryClient: client }], i18n] },
  });
  try {
    await page.get("button").trigger("click");
    await flushPromises();
    const field = page.get("input");
    field.element.focus();
    expect(document.activeElement).toBe(field.element);
    await field.setValue("12");
    await field.trigger("change");
    await page.setProps({
      policy: {
        retentionDays: 365,
        historyDisabled: false,
        activeSeconds: 10,
        idleSeconds: 120,
      },
    });
    await page.get("form").trigger("submit");
    await flushPromises();
    expect(fetch.mock.calls[1][0]).toBe("/api/monitor");
    expect(JSON.parse(fetch.mock.calls[1][1].body)).toEqual({
      previous: policy,
      policy: {
        retentionDays: 365,
        historyDisabled: false,
        activeSeconds: 12,
        idleSeconds: 60,
      },
    });
    expect(page.emitted("denied")).toEqual([[403]]);
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});

it("links history charts, preserves gaps and recovers before permission loss", async () => {
  const client = new QueryClient();
  client.setQueryData(["session"], { username: "reader", role: "reader" });
  const now = Date.UTC(2026, 1, 1);
  const group = { partial: false, devices: [], total: [10, 20] };
  const p = {
    at: now,
    network: group,
    disks: group,
    cpu: 80,
    used: 20,
    step: 5000,
  };
  const earlier = {
    ...p,
    at: now - 60000,
    cpu: 0,
    used: 31,
    network: { ...group, total: [42, 0] },
  };
  const history = vi
    .fn()
    .mockRejectedValueOnce(new Error())
    .mockImplementationOnce(() => Response.json({ data: [earlier, p] }))
    .mockImplementationOnce(() => Response.json({ data: [] }))
    .mockImplementationOnce(() => Response.json({}, { status: 403 }));
  vi.stubGlobal("fetch", async (url: string) => {
    if (url.startsWith("/api/monitor/history")) return history(url);
    return Response.json({
      data:
        url === "/api/monitor"
          ? {
              mode: "mock",
              policy: {
                activeSeconds: 5,
                idleSeconds: 60,
                retentionDays: 30,
                historyDisabled: true,
              },
              historyFailed: true,
              sensors: [],
              cores: [],
              points: [p],
            }
          : { resources: [], mode: "mock" },
    });
  });
  const page = mount(Overview, {
    global: { plugins: [[VueQueryPlugin, { queryClient: client }], i18n] },
  });
  try {
    await flushPromises();
    expect(page.text()).toContain(i18n.global.t("historyFailed"));
    const range = page.get("select.range");
    expect(range.findAll("option")).toHaveLength(8);
    await range.setValue("60");
    await flushPromises();
    expect(history).toHaveBeenCalledWith(
      `/api/monitor/history?from=${now - 3600000}&to=${now}`,
    );
    expect(page.text()).toContain(i18n.global.t("historyError"));
    await client.invalidateQueries({ queryKey: ["history"] });
    await flushPromises();
    const svg = page.get("svg[tabindex]");
    expect(svg.findAll("path")[1].attributes("d")?.match(/M/g)).toHaveLength(2);
    await svg.trigger("keydown.left");
    expect(page.get(".charts b").text()).toBe("0%");
    expect(svg.attributes("aria-label")).toContain("0%");
    expect(page.findAll(".io svg[tabindex]")).toHaveLength(2);
    expect(page.get(".io svg[tabindex]").attributes("aria-label")).toContain(
      "42 B/s",
    );
    expect(page.text()).toContain("31%");
    expect(page.text()).toContain("42 B/s");
    expect(page.findAll("svg .cursor")).toHaveLength(5);
    await svg.trigger("keydown.right");
    expect(page.get(".charts b").text()).toBe("80%");
    vi.spyOn(svg.element, "getBoundingClientRect").mockReturnValue(
      new DOMRect(0, 0, 300, 92),
    );
    await svg.trigger("mousemove", { clientX: 295 });
    expect(page.get(".charts b").text()).toBe("0%");
    expect(svg.attributes("aria-label")).toContain("0%");
    expect(page.findAll(".io svg[tabindex]")).toHaveLength(2);
    expect(page.get(".io svg[tabindex]").attributes("aria-label")).toContain(
      "42 B/s",
    );
    await range.setValue("-1");
    expect(page.text()).toContain(i18n.global.t("invalidRange"));
    const fields = page.findAll('input[type="datetime-local"]');
    await fields[0].setValue("2026-01-01T00:00");
    await fields[1].setValue("2026-01-02T00:00");
    await flushPromises();
    expect(page.find("svg[tabindex]").exists()).toBe(false);
    expect(page.text()).toContain(i18n.global.t("empty"));
    await range.setValue("15");
    await flushPromises();
    expect(page.text()).toContain(i18n.global.t("forbidden"));
    expect(page.find("section").exists()).toBe(false);
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});
