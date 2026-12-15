// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi, afterEach } from "vitest";
import { VueQueryPlugin, QueryClient } from "@tanstack/vue-query";
import { i18n } from "../../i18n";
import Network from "./Network.vue";
const original = i18n.global.locale.value;
afterEach(() => {
  vi.unstubAllGlobals();
  i18n.global.locale.value = original;
  document.documentElement.classList.remove("dark");
});
it.each(["zh-CN", "en"] as const)(
  "limits listener lifetime and distinguishes missing counters (%s)",
  async (locale) => {
    i18n.global.locale.value = locale;
    document.documentElement.classList.toggle("dark", locale === "en");
    const client = new QueryClient();
    const fetch = vi.fn(async (path: string) =>
      Response.json({
        data: path.endsWith("listeners")
          ? [{ protocol: "tcp", local: "*:80", processes: "privateProcess" }]
          : {
              interfaces: [{ index: 1, name: "demo", bytes: [0, 100] }],
              dns: [],
            },
      }),
    );
    vi.stubGlobal("fetch", fetch);
    const wrapper = mount(Network, {
      props: { admin: false },
      global: { plugins: [i18n, [VueQueryPlugin, { queryClient: client }]] },
    });
    expect(wrapper.text()).toContain(i18n.global.t("loading"));
    await flushPromises();
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(wrapper.text()).toContain("0 B / 100 B");
    expect(wrapper.text()).toContain(i18n.global.t("scan_unavailable"));
    expect(wrapper.text()).toContain(i18n.global.t("empty"));
    await wrapper.setProps({ admin: true });
    await flushPromises();
    expect(wrapper.text()).toContain("privateProcess");
    fetch.mockImplementation(async () =>
      Response.json({ error: { code: "forbidden" } }, { status: 403 }),
    );
    await client.invalidateQueries({ queryKey: ["/api/network/listeners"] });
    await flushPromises();
    expect(wrapper.text()).not.toContain("privateProcess");
    expect(wrapper.text()).toContain(i18n.global.t("forbidden"));
    await wrapper.setProps({ admin: false });
    expect(wrapper.text()).not.toContain(i18n.global.t("netListen"));
    await client.invalidateQueries();
    await flushPromises();
    expect(wrapper.text()).not.toContain("demo");
    wrapper.unmount();
    client.clear();
  },
);
