// @vitest-environment jsdom
import { flushPromises, mount } from "@vue/test-utils";
import { VueQueryPlugin } from "@tanstack/vue-query";
import { expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import Packages from "./Packages.vue";

it.each(["zh-CN", "en"] as const)(
  "previews selection and clears sensitive results (%s)",
  async (locale) => {
    const old = i18n.global.locale.value;
    i18n.global.locale.value = locale;
    document.documentElement.classList.toggle("dark", locale === "en");
    const row = {
      name: "linux-image-amd64:amd64",
      current: "1",
      target: "2",
      kind: "security",
      held: true,
      download: 50,
      space: -5,
      downgrade: false,
    };
    let status = "success";
    const calls: unknown[] = [];
    vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "csrf" } });
      if (init.body) calls.push(JSON.parse(String(init.body)));
      if (status === "forbidden")
        return Response.json({ error: { code: status } }, { status: 403 });
      return Response.json({
        data: {
          status,
          id: "fixture",
          updatedAt: 100,
          request: { action: "all", names: [] },
          report: {
            services: ["demo.service"],
            updates: [row],
            changes: [
              row,
              { ...row, name: "old:amd64", target: "" },
              { ...row, name: "dep:amd64", downgrade: true },
            ],
          },
        },
      });
    });
    const wrapper = mount(Packages, {
      global: { plugins: [VueQueryPlugin, i18n] },
    });
    try {
      await flushPromises();
      expect(wrapper.text()).toContain("demo.service");
      for (const key of [
        "pkgHeld",
        "pkgDelete",
        "pkgDown",
        "pkgKernel",
        "pkgService",
        "pkg_security",
      ])
        expect(wrapper.text()).toContain(i18n.global.t(key));
      await wrapper.get("input[type=checkbox]").setValue(true);
      await wrapper.findAll("button")[2]!.trigger("click");
      await flushPromises();
      expect(calls).toEqual([{ action: "selected", names: [row.name] }]);
      for (status of ["failed", "forbidden"]) {
        await wrapper.findAll("button")[1]!.trigger("click");
        await flushPromises();
        expect(wrapper.text()).not.toContain(row.name);
        expect(wrapper.text()).not.toContain(i18n.global.t("pkgEmpty"));
        expect(wrapper.text()).toContain(
          i18n.global.t(status === "failed" ? "pkgFailed" : status),
        );
      }
    } finally {
      wrapper.unmount();
      i18n.global.locale.value = old;
      document.documentElement.classList.remove("dark");
      vi.unstubAllGlobals();
    }
  },
);
