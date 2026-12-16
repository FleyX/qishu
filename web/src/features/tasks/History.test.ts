// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { createMemoryHistory, createRouter } from "vue-router";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import History from "./History.vue";

it.each(["reader", "admin"])("limits execution output for %s", async (role) => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/tasks", component: History }],
  });
  const timer = "task.timer",
    id = "a".repeat(32);
  await router.push({ path: "/tasks", query: { timer, id } });
  const client = new QueryClient();
  client.setQueryData(["session"], { username: "demo", role });
  let status = 200;
  const fetch = vi.fn(async (path: string) => {
    if (path.includes("/logs"))
      return status === 200
        ? Response.json({
            data: {
              state: "available",
              lines: [
                { at: 10, text: "progress" },
                { at: 11, text: "attempt 2" },
                { at: 12, text: "timeout" },
                { at: 13, text: "exit 124" },
              ],
            },
          })
        : Response.json({ error: { code: "forbidden" } }, { status });
    return Response.json({
      data: {
        partial: true,
        items: [{ id, start: 10, end: 1234, result: "success", exit: 0 }],
      },
    });
  });
  vi.stubGlobal("fetch", fetch);
  const view = mount(History, {
    props: { timer },
    global: {
      plugins: [router, i18n, [VueQueryPlugin, { queryClient: client }]],
    },
  });
  try {
    await flushPromises();
    expect(view.text()).toContain("1224");
    expect(view.text()).toContain(i18n.global.t("taskPartial"));
    await view.get("select").setValue("failed");
    expect(view.find("tbody").exists()).toBe(false);
    await view.get("select").setValue("success");
    await view.get("input[type=search]").setValue(id);
    expect(view.find("tbody").exists()).toBe(role === "admin");
    await view.get("input[type=search]").setValue("");
    expect(view.get("tbody").text()).toContain("1224");
    if (role === "admin") {
      expect(view.text()).toContain("progress");
      expect(view.text()).toContain(
        i18n.global.t("attemptNumber", { value: 2 }),
      );
      expect(view.text()).toContain(i18n.global.t("attemptTimedOut"));
      expect(view.text()).toContain(
        i18n.global.t("attemptExit", { value: 124 }),
      );
      status = 403;
      await client.invalidateQueries({ queryKey: ["taskLogs"] });
      await flushPromises();
    } else expect(fetch).toHaveBeenCalledTimes(1);
    expect(view.text()).toContain(i18n.global.t("forbidden"));
    expect(view.text()).not.toContain("progress");
  } finally {
    view.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});

it("shows empty history only after a complete read", async () => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/tasks", component: History }],
  });
  await router.push("/tasks");
  const client = new QueryClient();
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(
      Response.json({ error: { code: "unavailable" } }, { status: 503 }),
    )
    .mockResolvedValueOnce(
      Response.json({ data: { partial: true, items: [] } }),
    )
    .mockResolvedValueOnce(
      Response.json({ data: { partial: false, items: [] } }),
    );
  vi.stubGlobal("fetch", fetch);
  const view = mount(History, {
    props: { timer: "test.timer" },
    global: {
      plugins: [router, i18n, [VueQueryPlugin, { queryClient: client }]],
    },
  });
  try {
    await flushPromises();
    expect(view.text()).toContain(i18n.global.t("taskError"));
    expect(view.text()).not.toContain(i18n.global.t("noRuns"));
    await view.get("button").trigger("click");
    await flushPromises();
    expect(view.text()).toContain(i18n.global.t("taskPartial"));
    expect(view.text()).not.toContain(i18n.global.t("noRuns"));
    await client.invalidateQueries({ queryKey: ["taskHistory"] });
    await flushPromises();
    expect(view.text()).toContain(i18n.global.t("noRuns"));
  } finally {
    view.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});
