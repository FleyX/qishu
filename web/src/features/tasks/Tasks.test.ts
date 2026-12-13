// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { createMemoryHistory, createRouter } from "vue-router";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Tasks from "./Tasks.vue";
const row = {
  name: "demo.timer",
  owner: "external",
  active: "active",
  boot: "disabled",
  rules: ["OnCalendar=daily"],
  schedule: "known",
  nextState: "known",
  next: 2000,
};
async function setup(recent: boolean) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/tasks", component: Tasks }],
  });
  await router.push("/tasks");
  const client = new QueryClient();
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const response = (items: (typeof row)[], partial = false) =>
    Response.json({
      data: {
        mode: "native",
        at: 1000,
        items,
        upcoming: items.slice(0, 1),
        partial,
      },
    });
  fetch.mockResolvedValue(response([row]));
  const page = mount(Tasks, {
    props: { recent },
    global: {
      plugins: [router, i18n, [VueQueryPlugin, { queryClient: client }]],
    },
  });
  async function reload(res: Response) {
    fetch.mockResolvedValue(res);
    await client.invalidateQueries({ queryKey: ["tasks"] });
    await flushPromises();
  }
  return {
    page,
    reload,
    response,
    close() {
      page.unmount();
      client.clear();
      vi.unstubAllGlobals();
    },
  };
}
it("distinguishes upcoming, incomplete, empty, failed and revoked snapshots", async () => {
  const { page, reload, response, close } = await setup(true);
  try {
    await flushPromises();
    expect(page.get("a").attributes("href")).toBe("/tasks");
    expect(page.text()).toContain("demo.timer");
    await reload(response([]));
    expect(page.text()).toContain(i18n.global.t("noUpcoming"));
    await reload(response([], true));
    expect(page.text()).toContain(i18n.global.t("taskPartial"));
    expect(page.text()).not.toContain(i18n.global.t("noUpcoming"));
    await reload(new Response(null, { status: 503 }));
    expect(page.text()).toContain(i18n.global.t("taskError"));
    await reload(response([row]));
    await reload(new Response(null, { status: 403 }));
    expect(page.text()).not.toContain("demo.timer");
    expect(page.text()).toContain(i18n.global.t("forbidden"));
  } finally {
    close();
  }
});
it("paginates read-only timer fields and distinguishes gaps", async () => {
  const { page, reload, response, close } = await setup(false);
  try {
    await flushPromises();
    expect(page.text()).toContain("OnCalendar=daily");
    await reload(
      response(
        Array.from({ length: 51 }, (_, i) => ({
          ...row,
          name: i + ".timer",
          owner: "unknown",
          boot: "na",
          schedule: "failed",
          rules: [],
        })),
        true,
      ),
    );
    expect(page.findAll("tbody tr")).toHaveLength(50);
    for (const key of ["task_unknown", "task_na", "ioFailed"])
      expect(page.text()).toContain(i18n.global.t(key));
    await page.get('a[href*="page=2"]').trigger("click");
    await flushPromises();
    expect(page.text()).toContain("50.timer");
    expect(page.findAll("tbody tr")).toHaveLength(1);
  } finally {
    close();
  }
});
