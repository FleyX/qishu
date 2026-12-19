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

it("discards key material between targets and on loss of access", async () => {
  const response = (data: object) => Response.json({ data });
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(
      response({
        mode: "native",
        available: true,
        partial: false,
        skipped: [],
        failed: [],
        items: ["tank/a", "tank/b"].map((name) => ({
          name,
          kind: "filesystem",
          properties: [],
        })),
      }),
    )
    .mockResolvedValueOnce(response({ csrf: "test" }))
    .mockResolvedValueOnce(
      response({
        code: "preview",
        ticket: "once",
        state: "available",
        poolId: "1",
      }),
    );
  vi.stubGlobal("fetch", fetch);
  const client = new QueryClient();
  const page = mount(Datasets, {
    props: { admin: true },
    global: {
      plugins: [i18n, [VueQueryPlugin, { queryClient: client }]],
      stubs: { ElDrawer: { template: "<aside><slot/></aside>" } },
    },
  });
  try {
    await flushPromises();
    expect(page.find("aside").exists()).toBe(false);
    for (const name of ["tank/a", "tank/b"]) {
      const row = page.get('[data-search-target="' + name + '"]');
      await row.get("summary").trigger("click");
      await row.trigger("toggle");
      expect(row.find("input,form").exists()).toBe(false);
      await row
        .findAll("button")
        .find((b) => b.text() === i18n.global.t("key_title"))!
        .trigger("click");
      const input = page.get("aside").get("input");
      expect(input.element.value).toBe(name);
      expect(input.element.disabled).toBe(true);
      expect(page.find("input[type=password]").exists()).toBe(false);
      if (name === "tank/a") {
        await page
          .findAll("aside button")
          .find((b) => b.text() === i18n.global.t("key_change"))!
          .trigger("click");
        await flushPromises();
        await page.get("input[type=password]").setValue("synthetic");
        await page.findAll("aside button").at(-1)!.trigger("click");
        expect(page.find("aside").exists()).toBe(false);
      }
    }
    await page.setProps({ admin: false });
    expect(page.find("aside").exists()).toBe(false);
    expect(fetch).toHaveBeenCalledTimes(3);
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});
