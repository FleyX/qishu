// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi, afterEach } from "vitest";
import { i18n } from "../../i18n";
import Services from "./Services.vue";
const original = i18n.global.locale.value;
afterEach(() => {
  vi.unstubAllGlobals();
  i18n.global.locale.value = original;
  document.documentElement.classList.remove("dark");
});
it.each(["zh-CN", "en"] as const)(
  "clears the preview and limits reader access (%s)",
  async (locale) => {
    i18n.global.locale.value = locale;
    document.documentElement.classList.toggle("dark", locale === "en");
    const calls: string[] = [];
    const unit = {
      name: "ssh.service",
      active: "active",
      sub: "running",
      boot: "disabled",
    };
    vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "token" } });
      if (path === "/api/dashboard/stopped")
        return Response.json({ data: ["demo.service"] });
      const q = JSON.parse(String(init.body));
      calls.push(q.action);
      const data =
        q.action === "list"
          ? { code: "ok", units: [unit] }
          : {
              code: "ok",
              detail: {
                ...unit,
                dependencies: ["Requires=private.target"],
                actions: ["stop"],
                reason: "",
                critical: true,
              },
              ticket: q.action === "stop" ? "preview" : undefined,
            };
      return Response.json({ data });
    });
    const w = mount(Services, {
      props: { admin: true },
      global: {
        plugins: [i18n],
        stubs: {
          RouterLink: true,
          ElDrawer: { template: "<div><slot/></div>" },
          ElDialog: {
            props: ["modelValue"],
            template:
              '<div v-if="modelValue"><slot/><slot name="footer"/></div>',
          },
        },
      },
    });
    await flushPromises();
    expect(w.text()).toContain("disabled");
    expect(w.text()).toContain("demo.service");
    await w.get("select").setValue("failed");
    expect(w.text()).not.toContain("ssh.service");
    await w.get("select").setValue("");
    await w
      .findAll("button")
      .find((b) => b.text() === "ssh.service")!
      .trigger("click");
    await flushPromises();
    expect(w.text()).toContain("private.target");
    await w.get("article button").trigger("click");
    await flushPromises();
    await w.get("input[type=password]").setValue("synthetic");
    expect(
      w.findAll("article button").at(-1)?.attributes("disabled"),
    ).toBeDefined();
    await w.setProps({ admin: false });
    await flushPromises();
    expect(w.text()).not.toContain("private.target");
    expect(w.text()).not.toContain("demo.service");
    expect(w.find("input[type=password]").exists()).toBe(false);
    expect(w.findAll("button").some((b) => b.text() === "ssh.service")).toBe(
      false,
    );
    expect(calls).toEqual(["list", "detail", "stop", "list"]);
    w.unmount();
  },
);

it("keeps failed units visible when alerts are unavailable and avoids empty success on failure", async () => {
  let failed = false;
  vi.stubGlobal("fetch", async (path: string) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "token" } });
    if (path === "/api/dashboard/stopped")
      return Response.json({ error: { code: "unavailable" } }, { status: 503 });
    return Response.json({
      data: failed
        ? { code: "failed" }
        : {
            code: "partial",
            units: [
              {
                name: "example.service",
                active: "failed",
                sub: "failed",
                boot: "enabled",
              },
            ],
          },
    });
  });
  const w = mount(Services, {
    props: { admin: true },
    global: { plugins: [i18n], stubs: { RouterLink: true } },
  });
  await flushPromises();
  expect(w.text()).toContain("example.service");
  expect(w.text()).toContain(i18n.global.t("sv_partial"));
  expect(w.get("p[role=alert]").text()).toContain("停止告警");
  failed = true;
  await w.get("button").trigger("click");
  await flushPromises();
  expect(w.text()).toContain(i18n.global.t("sv_error"));
  expect(w.text()).not.toContain(i18n.global.t("empty"));
  w.unmount();
});
