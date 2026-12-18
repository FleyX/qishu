// @vitest-environment jsdom
import { VueQueryPlugin } from "@tanstack/vue-query";
import AuthForm from "./features/auth/AuthForm.vue";
import { mount, flushPromises } from "@vue/test-utils";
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
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockResolvedValue(
        Response.json({ data: { username: "test", role: "reader" } }),
      ),
  );
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/", component: { template: "<div/>" } }],
  });
  const reveal = vi.fn();
  HTMLElement.prototype.scrollIntoView = reveal;
  await router.push("/");
  const page = mount(App, {
    attachTo: document.body,
    global: { plugins: [router, i18n, VueQueryPlugin] },
  });
  try {
    await flushPromises();
    expect(reveal.mock.contexts).toContain(
      page.get('.links a[href="/"]').element,
    );
    expect(document.documentElement.classList.contains("dark")).toBe(true);
    expect(page.find('a[href="/zfs/schedules"]').exists()).toBe(false);
    expect(page.find('.tools a[href="/operations"]').exists()).toBe(false);
    expect(page.get(".dock a").attributes("href")).toBe("/notifications");
    reveal.mockClear();
    await page.get(".group").trigger("click");
    expect(reveal).not.toHaveBeenCalled();
    expect(page.find('a[href="/disks"]').exists()).toBe(false);
    expect(localStorage.getItem("closedGroups")).toContain("storageGroup");
    await page.get('[aria-label="收起导航"]').trigger("click");
    expect(page.get(".shell").classes()).toContain("collapsed");
    const link = page.get<HTMLAnchorElement>('a[href="/network"]').element;
    link.focus();
    expect(document.activeElement).toBe(link);
    expect(link.getAttribute("aria-label")).toBe("网络状态");
    await page.get(".account > button").trigger("click");
    await page.get('[title="切换主题"]').trigger("click");
    expect(document.documentElement.classList.contains("dark")).toBe(false);
    await page
      .findAll(".tools button")
      .find((button) => button.text() === "English")!
      .trigger("click");
    expect(page.get("header").text()).toContain("Overview");
    await page.get(".menu button").trigger("keydown", { key: "Escape" });
    expect(document.activeElement).toBe(page.get(".account > button").element);
    expect(page.get(".menu").isVisible()).toBe(false);
    localStorage.clear();
  } finally {
    Reflect.deleteProperty(HTMLElement.prototype, "scrollIntoView");
    page.unmount();
    vi.unstubAllGlobals();
  }
});

it("checks access before rendering a refreshed password page and submits keyboard forms", async () => {
  i18n.global.locale.value = "zh-CN";
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }));
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(
      Response.json({ error: { code: "forbidden" } }, { status: 403 }),
    )
    .mockResolvedValueOnce(
      Response.json({ error: { code: "unauthorized" } }, { status: 401 }),
    )
    .mockResolvedValueOnce(Response.json({ data: { csrf: "first" } }))
    .mockResolvedValueOnce(
      Response.json({ data: { username: "test", role: "reader" } }),
    )
    .mockResolvedValueOnce(Response.json({ data: { csrf: "wrong" } }))
    .mockResolvedValueOnce(
      Response.json(
        { error: { code: "invalid_credentials" } },
        { status: 401 },
      ),
    )
    .mockResolvedValueOnce(Response.json({ data: { csrf: "second" } }))
    .mockResolvedValueOnce(Response.json({ data: { status: "ok" } }));
  vi.stubGlobal("fetch", fetch);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: "/", component: { template: "<div/>" } },
      { path: "/password", component: AuthForm },
    ],
  });
  await router.push("/password");
  const page = mount(App, {
    global: { plugins: [router, i18n, VueQueryPlugin] },
  });
  try {
    expect(page.get('[role="status"]').text()).toContain("检查会话");
    await flushPromises();
    expect(page.get('[role="alert"]').text()).toContain("拒绝");
    expect(page.find("form").exists()).toBe(false);
    await page.get("main button").trigger("click");
    await flushPromises();
    expect(page.get("h1").text()).toBe("登录");
    expect(page.get("input").attributes()).toHaveProperty("required");
    for (const [a, b] of [
      ["test", "synthetic"],
      ["wrong", "replacement"],
      ["synthetic", "replacement"],
    ]) {
      const fields = page.findAll("input");
      await fields[0].setValue(a);
      await fields[1].setValue(b);
      if (a !== "test") {
        await fields[2].setValue("mismatch");
        await page.get("form").trigger("submit");
        expect(page.get('[role="alert"]').text()).toContain("不一致");
        await fields[2].setValue(b);
      }
      expect(page.get("form button").attributes("type")).toBe("submit");
      await page.get("form").trigger("submit");
      await flushPromises();
      if (a === "test") expect(page.get("h1").text()).toBe("修改密码");
      if (a === "wrong") {
        expect(page.get('[role="alert"]').text()).toContain("当前密码错误");
        expect(page.get("h1").text()).toBe("修改密码");
      }
    }
    expect(fetch).toHaveBeenLastCalledWith(
      "/api/password",
      expect.objectContaining({
        headers: expect.objectContaining({ "X-CSRF-Token": "second" }),
        body: JSON.stringify({
          password: "synthetic",
          newPassword: "replacement",
        }),
      }),
    );
    expect(page.get("h1").text()).toBe("登录");
    expect(page.get('[role="alert"]').text()).toContain("已修改");
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});

it.each(["diagnostics", "packages", "zfs/schedules", "operations"])(
  "denies a reader opening %s before loading details",
  async (name) => {
    i18n.global.locale.value = "zh-CN";
    vi.stubGlobal("matchMedia", () => ({
      matches: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }));
    const fetch = vi
      .fn()
      .mockResolvedValue(
        Response.json({ data: { username: "guest", role: "reader" } }),
      );
    vi.stubGlobal("fetch", fetch);
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: "/", component: { template: "<div/>" } },
        {
          path: "/" + name,
          name,
          component: { template: "<table/>" },
        },
      ],
    });
    await router.push("/" + name);
    const page = mount(App, {
      global: { plugins: [router, i18n, VueQueryPlugin] },
    });
    try {
      await flushPromises();
      expect(page.get('[role="alert"]').text()).toContain("仅面板管理员");
      expect(page.find('a[href="/' + name + '"]').exists()).toBe(false);
      expect(page.find("table").exists()).toBe(false);
      expect(fetch).toHaveBeenCalledTimes(1);
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
    }
  },
);

it("keeps the administrator out of management routes while observing", async () => {
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }));
  vi.stubGlobal("fetch", async () =>
    Response.json({
      data: { username: "observer", role: "admin", observation: true },
    }),
  );
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: "/power", component: { template: "<form/>" } },
      { path: "/password", component: AuthForm },
      {
        path: "/services",
        component: {
          props: ["admin"],
          template: "<p id='service-role'>{{ admin }}</p>",
        },
      },
    ],
  });
  await router.push("/power");
  const page = mount(App, {
    global: { plugins: [router, i18n, VueQueryPlugin] },
  });
  try {
    await flushPromises();
    expect(page.text()).toContain(i18n.global.t("observation"));
    expect(page.find('a[href="/power"]').exists()).toBe(false);
    expect(page.find('a[href="/settings"]').exists()).toBe(false);
    for (const path of ["/power", "/password"]) {
      await router.push(path);
      await flushPromises();
      expect(page.find("form").exists()).toBe(false);
      expect(page.text()).toContain(i18n.global.t("observationDenied"));
    }
    await router.push("/services");
    await flushPromises();
    expect(page.get("#service-role").text()).toBe("false");
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
