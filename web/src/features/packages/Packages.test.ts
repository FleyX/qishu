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
          request: { action: "selected", names: [row.name] },
          report: {
            services: ["demo.service"],
            updates: [row],
            changes: [
              row,
              { ...row, name: "old:amd64", target: "" },
              { ...row, name: "dep:amd64", downgrade: true },
              { ...row, name: "extra:amd64", held: false },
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
      expect(
        wrapper
          .findAll("tr")
          .find((r) => r.text().includes("extra:amd64"))
          ?.text(),
      ).toContain(i18n.global.t("pkgExtra"));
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
      await wrapper.get("select").setValue("regular");
      expect(wrapper.find("input[type=checkbox]").exists()).toBe(false);
      expect(wrapper.text()).toContain("extra:amd64");
      await wrapper.get("select").setValue("");
      expect(wrapper.get("input[type=checkbox]").element).toMatchObject({
        checked: false,
      });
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

it("confirms the complete plan, shows partial effects and clears them on revocation", async () => {
  const target = "demo:amd64=2";
  let revoked = false,
    submitted = false;
  const row = {
    name: "demo:amd64",
    current: "1",
    target: "2",
    kind: "regular",
    held: false,
    downgrade: false,
    download: 5,
    space: 2,
  };
  vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "test" } });
    if (revoked)
      return Response.json(
        { error: { code: "unauthorized" } },
        { status: 401 },
      );
    if (path === "/api/packages/upgrade") {
      expect(JSON.parse(String(init.body))).toEqual({
        id: "preview",
        target,
        confirmed: true,
        password: "test",
      });
      submitted = true;
    }
    return Response.json({
      data: {
        id: "preview",
        updatedAt: 1,
        target,
        status: submitted ? "partial" : "success",
        request: { action: submitted ? "upgrade" : "all", names: [] },
        report: { services: [], changes: [row], updates: [row] },
        upgrade: submitted
          ? {
              code: "partial",
              reason: "install",
              reboot: "unknown",
              rows: [
                { ...row, version: "2", status: "install ok half-configured" },
              ],
            }
          : undefined,
      },
    });
  });
  const wrapper = mount(Packages, {
    global: { plugins: [VueQueryPlugin, i18n] },
  });
  try {
    await flushPromises();
    await wrapper.get("input[type=password]").setValue("test");
    expect(wrapper.get("form button").attributes("disabled")).toBeDefined();
    await wrapper.get("form input").setValue(target);
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(submitted).toBe(true);
    expect(wrapper.find("form").exists()).toBe(false);
    expect(wrapper.text()).toContain("half-configured");
    expect(wrapper.text()).toContain(i18n.global.t("reboot_unknown"));
    revoked = true;
    await wrapper.findAll("button")[1]!.trigger("click");
    await flushPromises();
    expect(wrapper.text()).not.toContain(row.name);
  } finally {
    wrapper.unmount();
    vi.unstubAllGlobals();
  }
});

it.each(["zh-CN", "en"] as const)(
  "separates reboot history from current evidence (%s)",
  async (locale) => {
    const old = i18n.global.locale.value;
    i18n.global.locale.value = locale;
    vi.stubGlobal("fetch", async () =>
      Response.json({
        data: {
          status: "success",
          request: { action: "upgrade", names: [] },
          upgrade: {
            code: "success",
            reason: "completed",
            recordedReboot: "yes",
            reboot: "no",
          },
        },
      }),
    );
    const wrapper = mount(Packages, {
      global: { plugins: [VueQueryPlugin, i18n] },
    });
    try {
      await flushPromises();
      const text = wrapper.get("aside").text();
      expect(text).toContain(
        i18n.global.t("pkgRecordedReboot") +
          " · " +
          i18n.global.t("reboot_yes"),
      );
      expect(text).toContain(
        i18n.global.t("pkgCurrentReboot") + " · " + i18n.global.t("reboot_no"),
      );
      expect(text).toContain("DKMS");
    } finally {
      wrapper.unmount();
      vi.unstubAllGlobals();
      i18n.global.locale.value = old;
    }
  },
);

it.each(["zh-CN", "en"] as const)(
  "keeps installation and availability separate (%s)",
  async (locale) => {
    const old = i18n.global.locale.value;
    i18n.global.locale.value = locale;
    const data = {
      status: "success",
      request: { action: "install", names: ["zfs"] },
      report: {
        changes: [
          {
            name: "zfsutils-linux:amd64",
            current: "",
            target: "1",
            kind: "regular",
            download: 1,
            space: 2,
          },
        ],
        updates: [],
        services: [],
      },
      target: "zfsutils-linux:amd64=1",
      upgrade: { feature: "zfs", code: "success" },
      availability: "unavailable",
    };
    vi.stubGlobal("fetch", async () => Response.json({ data }));
    const page = mount(Packages, {
      global: { plugins: [VueQueryPlugin, i18n] },
    });
    try {
      await flushPromises();
      for (const key of [
        "installVerified",
        "scan_unavailable",
        "limit_zfs",
        "installRisk",
        "package_install_confirm",
      ])
        expect(page.text()).toContain(i18n.global.t(key));
      expect(page.text()).not.toContain(i18n.global.t("pkgEmpty"));
      expect(page.text()).not.toContain(i18n.global.t("package_all"));
      expect(page.get("form button").attributes("disabled")).toBeDefined();
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
      i18n.global.locale.value = old;
    }
  },
);

it.each(["zh-CN", "en"] as const)(
  "explains install refusals (%s)",
  async (locale) => {
    const old = i18n.global.locale.value;
    i18n.global.locale.value = locale;
    try {
      for (const installReason of [
        "check",
        "present",
        "source",
        "apt",
        "tools",
        "helper",
        "conflict",
      ]) {
        vi.stubGlobal("fetch", async () =>
          Response.json({
            data: {
              status: "failed",
              request: { action: "install", names: ["zfs"] },
              installReason,
            },
          }),
        );
        const page = mount(Packages, {
          global: { plugins: [VueQueryPlugin, i18n] },
        });
        try {
          await flushPromises();
          const key = "install_" + installReason;
          expect(i18n.global.te(key, locale)).toBe(true);
          expect(page.get('[role="alert"]').text()).toContain("ZFS");
          expect(page.get('[role="alert"]').text()).toContain(
            i18n.global.t(key),
          );
        } finally {
          page.unmount();
        }
      }
    } finally {
      vi.unstubAllGlobals();
      i18n.global.locale.value = old;
    }
  },
);

it.each(["zh-CN", "en"] as const)(
  "removes a conflict and cancels without submitting credentials (%s)",
  async (locale) => {
    const old = i18n.global.locale.value;
    i18n.global.locale.value = locale;
    const calls: unknown[] = [];
    const data = {
      id: "batch",
      status: "failed",
      request: { action: "install", names: ["smart", "smb"] },
      installReason: "conflict",
      installConflict: ["samba:amd64", "smartmontools:amd64"],
    };
    const plan = {
      ...data,
      status: "success",
      request: { action: "install", names: ["smb"] },
      target: "samba:amd64=1",
      report: {
        updates: [],
        services: ["smbd.service"],
        changes: [
          {
            name: "samba:amd64",
            current: "",
            target: "1",
            download: 1,
            space: 2,
            kind: "regular",
          },
        ],
      },
    };
    vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "test" } });
      if (init.body) calls.push(JSON.parse(String(init.body)));
      return Response.json({ data: calls.length ? plan : data });
    });
    const page = mount(Packages, {
      global: { plugins: [VueQueryPlugin, i18n] },
    });
    try {
      await flushPromises();
      expect(page.text()).toContain(i18n.global.t("install_conflict"));
      expect(page.text()).toContain("samba:amd64 / smartmontools:amd64");
      expect(page.find("form").exists()).toBe(false);
      await page.get("input[type=checkbox]").setValue(false);
      await page
        .findAll("button")
        .find((b) => b.text() === i18n.global.t("package_install"))!
        .trigger("click");
      await flushPromises();
      expect(page.text()).toContain("smbd.service");
      await page.get("input[type=password]").setValue("synthetic");
      await page.findAll("form button")[1].trigger("click");
      await flushPromises();
      expect(calls).toEqual([
        { action: "install", names: ["smb"] },
        { action: "cancel", names: ["batch"] },
      ]);
      expect(page.get("input[type=password]").element).toMatchObject({
        value: "",
      });
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
      i18n.global.locale.value = old;
    }
  },
);

it.each(["zh-CN", "en"] as const)(
  "recovers a batch without replay and previews only verified missing items (%s)",
  async (locale) => {
    const previous = i18n.global.locale.value;
    i18n.global.locale.value = locale;
    const writes: unknown[] = [];
    let step = 0;
    const upgrade = {
      id: "operation",
      feature: "rclone,smart,zfs",
      code: "partial",
      reason: "interrupted",
      rows: [
        {
          name: "rclone:amd64",
          status: "install ok installed",
          version: "1",
          target: "1",
        },
        {
          name: "smartmontools:amd64",
          status: "absent",
          version: "",
          target: "1",
        },
        { name: "zfsutils-linux:amd64", status: "", version: "", target: "1" },
      ],
    };
    const reviews = [
      {
        feature: "rclone",
        software: "ok",
        resource: "readonly",
        eligible: false,
      },
      { feature: "smart", software: "missing", eligible: true },
      { feature: "zfs", software: "unknown", eligible: false },
    ];
    vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "test" } });
      if (init.body) writes.push(JSON.parse(String(init.body)));
      if (step === 1) throw Error();
      return Response.json({
        data: {
          id: "",
          status: "unknown",
          request: { action: "", names: [] },
          upgrade:
            step === 0
              ? { ...upgrade, code: "running", reason: "download" }
              : upgrade,
          reviews: step === 3 ? reviews : undefined,
        },
      });
    });
    const page = mount(Packages, {
      global: { plugins: [VueQueryPlugin, i18n] },
    });
    try {
      await flushPromises();
      expect(page.get("progress").attributes("value")).toBe("2");
      const refresh = async () => {
        step++;
        await page.findAll("button")[1].trigger("click");
        await flushPromises();
      };
      await refresh();
      expect(page.find("aside").exists()).toBe(false);
      await refresh();
      expect(page.text()).toContain("operation");
      for (const key of [
        "installRescan",
        "installSuccess",
        "installFailed",
        "installUnknown",
      ])
        expect(page.text()).toContain(i18n.global.t(key));
      expect(page.find("aside button").exists()).toBe(false);
      await refresh();
      expect(page.text()).toContain(i18n.global.t("scan_readonly"));
      expect(writes).toEqual([]);
      await page.get("aside button").trigger("click");
      await flushPromises();
      expect(writes).toEqual([{ action: "install", names: ["smart"] }]);
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
      i18n.global.locale.value = previous;
    }
  },
);
