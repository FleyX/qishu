// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Datasets from "./Datasets.vue";

it("shows datasets and distinguishes unavailable, empty and failed reads", async () => {
  const snapshot = (available: boolean, items: unknown[] = []) =>
    Response.json({
      data: {
        mode: "native",
        available,
        items,
        partial: false,
        skipped: [],
        failed: [],
      },
    });
  const fetch = vi.fn().mockResolvedValueOnce(
    snapshot(true, [
      {
        name: "tank/data",
        kind: "filesystem",
        used: 0,
        available: 1024,
        properties: [
          {
            name: "compression",
            value: "lz4",
            source: "inherited",
            from: "tank",
          },
          { name: "mountpoint", value: "/private", source: "local" },
        ],
      },
    ]),
  );
  vi.stubGlobal("fetch", fetch);
  const locale = i18n.global.locale.value;
  const client = new QueryClient();
  const page = mount(Datasets, {
    props: { admin: true },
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
    expect(page.get("summary").text()).toContain("lz4 · 继承自 tank");
    await page.get("input[type=search]").setValue("private");
    expect(page.find("[data-search-target]").exists()).toBe(false);
    await page.get("input[type=search]").setValue("LZ4");
    await page.get("select").setValue("volume");
    expect(page.find("[data-search-target]").exists()).toBe(false);
    await page.get("select").setValue("filesystem");
    expect(fetch).toHaveBeenCalledTimes(1);
    await page.get("summary").trigger("click");
    expect(page.get("details").element.open).toBe(true);
    await page.get("details").trigger("toggle");
    await page.get(".inventory button").trigger("click");
    await flushPromises();
    expect(page.text()).toContain("手动复制");
    expect(page.text()).toContain("0 B");
    expect(page.text()).toContain("1 KiB");
    expect(page.text()).toContain("/private");
    expect(page.text()).toContain("继承自 tank");
    await page.setProps({ admin: false });
    await flushPromises();
    expect(page.text()).not.toContain("/private");
    expect(fetch).toHaveBeenCalledTimes(1);
    await page.get("input[type=search]").setValue("");
    await page.get("select").setValue("");
    await refresh(
      snapshot(true, [{ name: "tank/data", kind: "volume", properties: [] }]),
    );
    document.documentElement.classList.add("dark");
    i18n.global.locale.value = "en";
    await flushPromises();
    expect(page.text()).toContain("ZVOL");
    await refresh(
      Response.json({
        data: {
          mode: "native",
          available: true,
          items: [{ name: "tank/data", kind: "volume", properties: [] }],
          partial: true,
          failed: ["cold"],
          skipped: [],
        },
      }),
    );
    expect(page.text()).toContain("tank/data");
    expect(page.get('[role="alert"]').text()).toContain("cold");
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
    expect(page.text()).toContain(i18n.global.t("dsError"));
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
    document.documentElement.classList.remove("dark");
    i18n.global.locale.value = locale;
  }
});
