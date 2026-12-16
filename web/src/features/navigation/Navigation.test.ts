// @vitest-environment jsdom
import { VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import Navigation from "./Navigation.vue";

function setup(props: { admin?: boolean; favorites?: boolean } = {}) {
  const link = {
    name: "Storage",
    icon: "grid",
    internal: "https://nas.invalid/",
    external: "",
    description: "Demo",
    group: "Tools",
    position: 1,
  };
  const data = {
    mode: "internal",
    links: [
      { id: "a", link, favorite: true },
      {
        id: "b",
        link: { ...link, name: "Hidden", group: "Media" },
        favorite: false,
      },
    ],
  };
  const fetch = vi.fn(async (path: string, init?: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "test" } });
    if (init?.method === "POST") {
      const body = JSON.parse(String(init.body));
      if (body.action === "mode") data.mode = body.mode;
      if (body.action === "unfavorite") data.links[0].favorite = false;
      return Response.json({ data: { status: "ok" } });
    }
    return Response.json({ data });
  });
  vi.stubGlobal("fetch", fetch);
  const page = mount(Navigation, {
    props,
    global: { plugins: [VueQueryPlugin, i18n] },
  });
  async function click(label: string) {
    await page
      .findAll("button")
      .find((b) => b.text() === label)!
      .trigger("click");
    await flushPromises();
  }
  return { data, fetch, page, click };
}

it("filters favorites, switches modes and discards deleted targets", async () => {
  const { page, data, click } = setup({ favorites: true });
  try {
    expect(page.text()).toContain("正在加载");
    await flushPromises();
    expect(page.text()).not.toContain("Hidden");
    expect(page.text()).not.toContain("新增链接");
    await click("外网");
    expect(page.text()).toContain("未设置所选地址");
    await click("内网");
    data.links.shift();
    await click("https://nas.invalid/");
    expect(page.text()).toContain("链接或收藏已变更");
    expect(page.text()).not.toContain("Storage");
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});

it("recovers from offline, removes a favorite and hides denied data", async () => {
  i18n.global.locale.value = "en";
  const { page, fetch, click } = setup({ favorites: true });
  try {
    await flushPromises();
    fetch.mockRejectedValueOnce(new Error());
    await click("Refresh");
    expect(page.text()).toContain("network");
    await click("Refresh");
    await click("Unfavorite");
    expect(page.text()).toContain("Add favorites");
    fetch.mockResolvedValueOnce(
      Response.json({ error: { code: "forbidden" } }, { status: 403 }),
    );
    await click("Refresh");
    expect(page.text()).toContain("Access denied");
    expect(page.text()).not.toContain("Add favorites");
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
    i18n.global.locale.value = "zh-CN";
  }
});

it("submits an admin edit through the form with CSRF", async () => {
  const { page, click, fetch } = setup({ admin: true });
  try {
    await flushPromises();
    await click("编辑链接");
    await page.get("form input").setValue("New");
    await page.get("form").trigger("submit");
    await flushPromises();
    const post = fetch.mock.calls.find(
      ([, init]) => init?.method === "POST",
    )![1]!;
    expect(post.headers).toMatchObject({ "X-CSRF-Token": "test" });
    expect(JSON.parse(String(post.body))).toMatchObject({
      action: "update",
      id: "a",
      link: { name: "New" },
    });
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});

it("opens only the displayed address for the selected mode without a referrer", async () => {
  const targets: string[] = [];
  const open = vi
    .spyOn(HTMLAnchorElement.prototype, "click")
    .mockImplementation(function (this: HTMLAnchorElement) {
      expect(this.rel).toBe("noreferrer");
      targets.push(this.href);
    });
  const { data, page, click } = setup({ favorites: true });
  try {
    data.links[0].link.external = "https://public.invalid/";
    await flushPromises();
    await click("https://nas.invalid/");
    await click("外网");
    await click("https://public.invalid/");
    data.links[0].link.external = "https://changed.invalid/";
    await click("https://public.invalid/");
    expect(page.text()).toContain("链接或收藏已变更");
    expect(targets).toEqual([
      "https://nas.invalid/",
      "https://public.invalid/",
    ]);
  } finally {
    page.unmount();
    open.mockRestore();
    vi.unstubAllGlobals();
  }
});

it("filters grouped manual links without contacting their destinations", async () => {
  const { page, fetch } = setup();
  try {
    await flushPromises();
    expect(page.findAll("h3").map((h) => h.text())).toEqual(["Tools", "Media"]);
    await page.get("select").setValue("gMedia");
    expect(page.find("[data-search-target=a]").exists()).toBe(false);
    expect(page.get("[data-search-target=b]").text()).toContain("Hidden");
    await page.get("input[type=search]").setValue("storage");
    expect(page.find("[data-search-target=b]").exists()).toBe(false);
    expect(fetch).toHaveBeenCalledTimes(1);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
