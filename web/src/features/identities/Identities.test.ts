// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { VueQueryPlugin } from "@tanstack/vue-query";
import { it, expect, vi, afterEach } from "vitest";
import { i18n } from "../../i18n";
import Identities from "./Identities.vue";

const original = i18n.global.locale.value;
afterEach(() => {
  vi.unstubAllGlobals();
  i18n.global.locale.value = original;
  document.documentElement.classList.remove("dark");
});
function page(admin: boolean, groups = false) {
  return mount(Identities, {
    props: { admin, groups },
    global: {
      plugins: [i18n, VueQueryPlugin],
      stubs: { ElDialog: { template: "<div><slot/></div>" }, ElSelect: true },
    },
  });
}
const user = {
  name: "alex",
  id: 1001,
  gid: 1001,
  primary: "family",
  extra: ["photos"],
  directory: "/home/alex",
  shell: "/bin/bash",
};
it.each(["zh-CN", "en"] as const)(
  "reviews changes and clears the form on revocation (%s)",
  async (locale) => {
    i18n.global.locale.value = locale;
    document.documentElement.classList.toggle("dark", locale === "en");
    const calls: Record<string, unknown>[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (path: string, init: RequestInit) => {
        if (path === "/api/csrf")
          return Response.json({ data: { csrf: "token" } });
        const q = JSON.parse(String(init.body));
        calls.push(q);
        const data =
          q.action === "list"
            ? {
                code: "ok",
                users: [user],
                groups: [{ name: "family", id: 1001, members: [] }],
              }
            : q.ticket
              ? { code: "partial", applied: ["primary"], missing: ["extra"] }
              : {
                  code: "preview",
                  ticket: "test",
                  id: 1001,
                  tasks: ["demo.timer"],
                  previous: "family",
                  previousExtra: ["photos"],
                };
        return Response.json({ data });
      }),
    );
    const p = page(true);
    await flushPromises();
    expect(p.text()).toContain("/home/alex");
    await p.get("tbody button").trigger("click");
    await p.get("form").trigger("submit");
    await flushPromises();
    expect(p.text()).toContain("demo.timer");
    const inputs = p.findAll("form input");
    await inputs[1]!.setValue("synthetic");
    await p.get("form").trigger("submit");
    expect(calls).toHaveLength(2);
    await inputs[0]!.setValue("alex");
    await p.get("form").trigger("submit");
    await flushPromises();
    expect(calls[2]).toMatchObject({
      ticket: "test",
      confirmTarget: "alex",
      password: "synthetic",
    });
    expect(p.get('[role="status"]').text()).toContain(
      i18n.global.t("li_partial"),
    );
    await p.get("tbody button").trigger("click");
    await p.setProps({ admin: false });
    await flushPromises();
    expect(p.find("form").exists()).toBe(false);
    expect(p.find("tbody button").exists()).toBe(false);
    expect(p.text()).not.toContain("/home/alex");
    await p.setProps({ groups: true });
    expect(p.text()).toContain("alex");
    p.unmount();
  },
);
it("distinguishes loading, forbidden and an empty response", async () => {
  let denied = true;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) =>
      path === "/api/csrf"
        ? Response.json({ data: { csrf: "token" } })
        : denied
          ? Response.json({ error: { code: "forbidden" } }, { status: 403 })
          : Response.json({ data: { code: "ok", users: [], groups: [] } }),
    ),
  );
  const p = page(false);
  expect(p.text()).toContain(i18n.global.t("li_loading"));
  await flushPromises();
  expect(p.get('[role="alert"]').text()).toContain(i18n.global.t("forbidden"));
  denied = false;
  await p.get("button").trigger("click");
  await flushPromises();
  expect(p.text()).toContain(i18n.global.t("li_empty"));
  p.unmount();
});

it.each(["zh-CN", "en"] as const)(
  "refreshes access after a lost reset response without replay (%s)",
  async (locale) => {
    i18n.global.locale.value = locale;
    document.documentElement.classList.toggle("dark", locale === "zh-CN");
    let writes = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (path: string, init: RequestInit) => {
        if (path === "/api/csrf")
          return Response.json({ data: { csrf: "token" } });
        const q = JSON.parse(String(init.body));
        if (q.action === "list")
          return Response.json({
            data: {
              code: "ok",
              users: [{ ...user, passwordState: writes ? "set" : "unset" }],
              groups: [],
            },
          });
        if (q.ticket) {
          writes++;
          throw new TypeError("offline");
        }
        return Response.json({
          data: { code: "preview", id: user.id, ticket: "demo" },
        });
      }),
    );
    const p = page(true);
    await flushPromises();
    expect(p.text()).toContain(i18n.global.t("li_password_unset"));
    expect(p.text()).toContain(i18n.global.t("li_login_open"));
    const button = p.get(
      'button[aria-label="' +
        i18n.global.t("identity_resetPassword") +
        ' alex"]',
    );
    await button.trigger("click");
    await p.get("form input").setValue("synthetic-reset");
    await p.get("form").trigger("submit");
    await flushPromises();
    expect(p.html()).not.toContain("synthetic-reset");
    const fields = p.findAll("form input");
    await fields[0]!.setValue("alex");
    await fields[1]!.setValue("synthetic-admin");
    await p.get("form").trigger("submit");
    await flushPromises();
    expect(writes).toBe(1);
    expect(p.text()).toContain(i18n.global.t("li_unknown"));
    expect(p.text()).toContain(i18n.global.t("li_password_set"));
    expect(p.find("form").exists()).toBe(false);
    p.unmount();
  },
);

it.each(["zh-CN", "en"] as const)(
  "keeps Samba credentials out of preview and clears them after submission (%s)",
  async (locale) => {
    i18n.global.locale.value = locale;
    const calls: Record<string, unknown>[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (path: string, init: RequestInit) => {
        if (path === "/api/csrf")
          return Response.json({ data: { csrf: "token" } });
        const q = JSON.parse(String(init.body));
        calls.push(q);
        if (q.action === "list")
          return Response.json({
            data: {
              code: "ok",
              users: [{ ...user, samba: "disabled" }],
              groups: [],
            },
          });
        if (q.ticket) throw new Error();
        return Response.json({
          data: { code: "preview", ticket: "ticket", samba: "disabled" },
        });
      }),
    );
    const p = page(true);
    await flushPromises();
    await p.get('button[aria-label*="Samba"]').trigger("click");
    const reset = p
      .findAll("button")
      .find((b) => b.text() === i18n.global.t("identity_sambaPassword"))!;
    await reset.trigger("click");
    await flushPromises();
    expect(calls[1]).toEqual({
      action: "sambaPassword",
      name: "alex",
      id: 1001,
    });
    await p.get('[autocomplete="new-password"]').setValue("synthetic-samba");
    await p
      .get('[autocomplete="current-password"]')
      .setValue("synthetic-admin");
    await p.get("form").trigger("submit");
    expect(calls).toHaveLength(2);
    await p.get('form [autocomplete="off"]').setValue("alex");
    await p.get("form").trigger("submit");
    await flushPromises();
    expect(calls[2]).toMatchObject({
      sambaPassword: "synthetic-samba",
      password: "synthetic-admin",
      ticket: "ticket",
      confirmTarget: "alex",
    });
    expect(p.text()).toContain(i18n.global.t("li_sambaRecover"));
    expect(p.html()).not.toContain("synthetic-");
    expect(p.find('input[type="password"]').exists()).toBe(false);
    p.unmount();
  },
);

it("shows retained ownership and requires the exact group name before ID reuse", async () => {
  const requests: unknown[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, init: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "test" } });
      const q = JSON.parse(String(init.body));
      requests.push(q);
      return Response.json({
        data:
          q.action === "list"
            ? {
                code: "ok",
                users: [user],
                groups: [{ id: 1001, name: "family", members: [] }],
              }
            : { code: "preview", id: 1100, reuse: true, ticket: "preview" },
      });
    }),
  );
  const p = page(true, true);
  try {
    await flushPromises();
    await p.get("input[type=search]").setValue("alex");
    expect(p.get("tbody").text()).toContain("family");
    await p.get("tbody button").trigger("click");
    expect(p.get("form").text()).toContain(i18n.global.t("li_keep"));
    await p.get("form button").trigger("click");
    await p.get(".account-tools .el-button--primary").trigger("click");
    const fields = p.findAll("form input");
    await fields[0]!.setValue("demo");
    await fields[1]!.setValue("1100");
    await p.get("form").trigger("submit");
    await flushPromises();
    expect(p.get('[role="alert"]').text()).toContain(i18n.global.t("li_reuse"));
    const confirmation = p.findAll("form input");
    await confirmation[0]!.setValue("other");
    await confirmation[1]!.setValue("synthetic");
    await p.get("form").trigger("submit");
    expect(requests).toHaveLength(2);
    expect(p.get('button[type="submit"]').attributes("disabled")).toBeDefined();
  } finally {
    p.unmount();
  }
});
