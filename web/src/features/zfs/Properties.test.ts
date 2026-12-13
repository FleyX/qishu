// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { it, vi, expect } from "vitest";
import { i18n } from "../../i18n";
import Properties from "./Properties.vue";

it("binds confirmation to the preview and never retries stale changes", async () => {
  const posts: Record<string, unknown>[] = [];
  const fetch = vi.fn(async (path: string, init: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "test" } });
    const q = JSON.parse(init.body as string);
    posts.push(q);
    if (q.confirmed)
      return Response.json(
        { error: { code: "dataset_changed" } },
        { status: 409 },
      );
    return Response.json({
      data: {
        version: "v1",
        code: "preview",
        risk: true,
        changes: [
          {
            name: "tank/a/b",
            after: {
              name: "sync",
              value: "disabled",
              source: "inherited",
              from: "tank/a",
            },
          },
        ],
      },
    });
  });
  vi.stubGlobal("fetch", fetch);
  const client = new QueryClient();
  const page = mount(Properties, {
    props: { name: "tank/a" },
    global: { plugins: [i18n, [VueQueryPlugin, { queryClient: client }]] },
  });
  try {
    for (const cancel of [true, false]) {
      await page.findAll("button")[1]!.trigger("click");
      await page.get('select[aria-label="sync"]').setValue("disabled");
      await page.get("form").trigger("submit");
      await flushPromises();
      expect(page.text()).toContain("tank/a/b");
      expect(page.text()).toContain(i18n.global.t("dsRisk"));
      await page.findAll("button")[cancel ? 1 : 0]!.trigger("click");
      await flushPromises();
      if (cancel) expect(posts).toHaveLength(1);
    }
    expect(posts).toHaveLength(3);
    expect(posts[2]).toEqual({ ...posts[1], confirmed: true, version: "v1" });
    expect(page.text()).toContain(i18n.global.t("dataset_changed"));
    expect(page.find("form").exists()).toBe(true);
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});
