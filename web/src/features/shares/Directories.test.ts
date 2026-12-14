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
