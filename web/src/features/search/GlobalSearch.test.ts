// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { createRouter, createMemoryHistory } from "vue-router";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import GlobalSearch from "./GlobalSearch.vue";

it("withdraws old results on session change and never navigates to the selected account", async () => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: ["/", "/accounts"].map((path) => ({
      path,
      component: { template: "<div/>" },
    })),
  });
  await router.push("/");
  const queryClient = new QueryClient();
  const user = { username: "owner", role: "admin" as const };
  let role = "admin";
  vi.stubGlobal("fetch", async (url: string) => {
    if (url.startsWith("/api/session?"))
      return Response.json({ data: { ...user, role } });
    if (url === "/api/accounts")
      return Response.json({ data: [{ username: "privateuser" }] });
    return Response.json({ error: { code: "unavailable" } }, { status: 503 });
  });
  const wrapper = mount(GlobalSearch, {
    props: { user, adminPages: ["accounts"] },
    attachTo: document.body,
    global: { plugins: [router, i18n, [VueQueryPlugin, { queryClient }]] },
  });
  try {
    window.dispatchEvent(
      new KeyboardEvent("keydown", { ctrlKey: true, key: "k" }),
    );
    await flushPromises();
    await flushPromises();
    expect(wrapper.text()).toContain("不可用");
    const input = wrapper.get("input");
    await input.setValue("storage pool");
    expect(wrapper.get("[role=option]").text()).toContain("ZFS 池");
    await input.setValue("prvusr");
    expect(wrapper.get("[role=option]").text()).toContain("privateuser");
    role = "reader";
    await input.trigger("keydown", { key: "Enter" });
    await flushPromises();
    expect(queryClient.getQueryData(["session"])).toEqual({ ...user, role });
    expect(wrapper.text()).not.toContain("privateuser");
    expect(router.currentRoute.value.path).toBe("/");
  } finally {
    wrapper.unmount();
    vi.unstubAllGlobals();
  }
});
