// @vitest-environment jsdom
import { VueQueryPlugin, QueryClient } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import Overview from "./Overview.vue";

it.each([401, 403])("advances, recovers and stops after %i", async (status) => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  const client = new QueryClient();
  client.setQueryData(["session"], { username: "test", role: "reader" });
  const live = {
    mode: "native",
    host: "box",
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
  const first = { at: 900000, cpu: 25, used: 62.5, load: [0, 1, 2] };
  const monitor = vi
    .fn()
    .mockResolvedValueOnce(Response.json({ data: { ...live, points: [] } }))
    .mockResolvedValueOnce(
      Response.json({ data: { ...live, points: [first] } }),
    )
    .mockRejectedValueOnce(new Error())
    .mockResolvedValueOnce(
      Response.json({
        data: { ...live, points: [first, { ...first, at: 920000, cpu: 50 }] },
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
              scannedAt: 1,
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
    expect(page.text()).toContain("5 MiB");
    const summary = page.get("summary").element as HTMLElement;
    summary.focus();
    expect(document.activeElement).toBe(summary);
    summary.click();
    expect(page.get("details").element.open).toBe(true);
    expect(page.text()).toContain("cpu2 · 0%");
    await tick();
    expect(page.text()).toContain(i18n.global.t("monitorError"));
    i18n.global.locale.value = "en";
    document.documentElement.classList.add("dark");
    await tick();
    expect(page.text()).toContain("Logical CPUs");
    expect(page.text()).toContain("50%");
    expect(
      page.findAll("svg path")[1].attributes("d")?.match(/M/g),
    ).toHaveLength(2);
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
