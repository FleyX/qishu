// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi, afterEach } from "vitest";
import { i18n } from "../../i18n";
import Directories from "./Directories.vue";
const original = i18n.global.locale.value;
afterEach(() => {
  vi.unstubAllGlobals();
  i18n.global.locale.value = original;
  document.documentElement.classList.remove("dark");
});
it.each(["zh-CN", "en"] as const)(
  "previews only group write and protects ACLs (%s)",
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
        const current = { uid: 1234, gid: 1234, mode: "2751" };
        const next = { ...current, mode: "2771" };
        return Response.json({
          data:
            q.action === "inspect"
              ? { code: "acl", current }
              : q.ticket
                ? { code: "ok", current: next }
                : { code: "preview", ticket: "test", current, next },
        });
      }),
    );
    const p = mount(Directories, {
      props: { admin: true },
      global: { plugins: [i18n] },
    });
    expect(p.text()).toContain(i18n.global.t("dir_empty"));
    await p.get("input").setValue("/srv/data");
    await p.findAll("input[type=checkbox]")[4]!.setValue(true);
    await p.get("form").trigger("submit");
    await flushPromises();
    expect(calls[0]).toMatchObject({
      action: "adjust",
      mode: "0020",
      remove: "0000",
    });
    expect(p.text()).toContain("2771");
    expect(p.get("input").attributes("disabled")).toBeDefined();
    await p.get("form").trigger("submit");
    await flushPromises();
    expect(calls[1]).toMatchObject({ confirmed: true, ticket: "test" });
    await p.get("button").trigger("click");
    await flushPromises();
    expect(p.text()).toContain(i18n.global.t("dir_acl"));
    expect(p.get("button[type=submit]").attributes("disabled")).toBeDefined();
    await p.setProps({ admin: false });
    expect(p.find("form").exists()).toBe(false);
    p.unmount();
  },
);

it.each(["zh-CN", "en"] as const)(
  "requires path and password for recursive permissions (%s)",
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
        return Response.json({
          data: q.ticket
            ? { code: "queued", operation: "job" }
            : {
                code: "preview",
                ticket: "ticket",
                summary: {
                  root: true,
                  changed: 3,
                  skipped: 1,
                  reasons: { acl: 1 },
                },
              },
        });
      }),
    );
    const p = mount(Directories, {
      props: { admin: true },
      global: { plugins: [i18n] },
    });
    await p.get("input").setValue("/srv/private");
    await p.get('input[value="all"]').setValue(true);
    const masks = p.findAll("fieldset input[type=text]");
    expect(masks).toHaveLength(4);
    await masks[0]!.setValue("2020");
    await masks[2]!.setValue("0020");
    await p.get("form").trigger("submit");
    await flushPromises();
    expect(calls[0]).toMatchObject({
      scope: "all",
      mode: "2020",
      fileMode: "0020",
    });
    expect(p.text()).toContain(i18n.global.t("dir_root"));
    expect(p.text()).toContain(i18n.global.t("skip_acl"));
    const confirm = p.findAll("input[type=text]").at(-1)!;
    await confirm.setValue("/other");
    await p.get("input[type=password]").setValue("synthetic");
    await p.get("form").trigger("submit");
    expect(calls).toHaveLength(1);
    await confirm.setValue("/srv/private");
    await p.get("form").trigger("submit");
    await flushPromises();
    expect(calls[1]).toMatchObject({
      confirm: "/srv/private",
      ticket: "ticket",
      password: "synthetic",
    });
    expect(p.find("input[type=password]").exists()).toBe(false);
    expect(p.get("a").attributes("href")).toBe("/operations");
    p.unmount();
  },
);
