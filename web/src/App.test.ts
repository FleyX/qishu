// @vitest-environment jsdom
import { mount } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { createRouter, createMemoryHistory } from "vue-router";
import { i18n } from "./i18n";
import App from "./App.vue";

it("switches theme, language and navigation without a server", async () => {
  vi.stubGlobal("matchMedia", () => ({
    matches: true,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }));
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/", component: { template: "<div/>" } }],
  });
  await router.push("/");
  const page = mount(App, { global: { plugins: [router, i18n] } });
  try {
    expect(document.documentElement.classList.contains("dark")).toBe(true);
    await page.get('[aria-label="收起导航"]').trigger("click");
    expect(page.get(".shell").classes()).toContain("collapsed");
    await page.get('[title="切换主题"]').trigger("click");
    expect(document.documentElement.classList.contains("dark")).toBe(false);
    await page.get(".tools button").trigger("click");
    expect(page.get("header").text()).toContain("Overview");
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
