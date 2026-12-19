// @vitest-environment jsdom
import { flushPromises, mount } from "@vue/test-utils";
import { VueQueryPlugin } from "@tanstack/vue-query";
import { expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import Shares from "./Shares.vue";
import { messages } from "./messages";

it.each(["zh-CN", "en"] as const)(
  "shows setup, requires a separate target and clears revoked data (%s)",
  async (locale) => {
    const previous = i18n.global.locale.value;
    i18n.global.locale.value = locale;
    document.documentElement.classList.toggle("dark", locale === "en");
    const calls: Record<string, unknown>[] = [];
    let failed = false;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (path: string, init: RequestInit) => {
        if (path === "/api/csrf")
          return Response.json({ data: { csrf: "test" } });
        const q = JSON.parse(String(init.body));
        calls.push(q);
        if (failed)
          return Response.json(
            { error: { code: "forbidden" } },
            { status: 403 },
          );
        return Response.json({
          data:
            q.action === "preview"
              ? {
                  code: "preview",
                  ticket: "one",
                  smb: {
                    state: "ready",
                    service: "active",
                    entries: ["archive"],
                    missing: [],
                  },
                  nfs: {
                    state: "missing",
                    service: "missing",
                    entries: [],
                    missing: ["/usr/sbin/exportfs"],
                  },
                  references: {
                    complete: false,
                    users: ["sam"],
                    groups: [],
                    uids: [],
                    gids: [],
                  },
                }
              : { code: "restored" },
        });
      }),
    );
    const page = mount(Shares, {
      props: { admin: false },
      global: {
        plugins: [VueQueryPlugin, i18n],
        stubs: { ElDialog: { template: '<div class="dialog"><slot/></div>' } },
      },
    });
    try {
      await flushPromises();
      expect(calls).toHaveLength(0);
      await page.setProps({ admin: true });
      expect(page.text()).toContain(messages[locale].reading);
      await flushPromises();
      expect(page.text()).toContain("archive");
      expect(page.text()).toContain("apt install nfs-kernel-server");
      expect(page.text()).toContain(messages[locale].incomplete);
      expect(page.text()).toContain("sam");
      await page.get(".protocols button").trigger("click");
      const inputs = page.findAll(".dialog input");
      await inputs[0]!.setValue("/etc/exports");
      await inputs[1]!.setValue("synthetic");
      await page.get(".dialog form").trigger("submit");
      expect(calls).toHaveLength(1);
      await inputs[0]!.setValue("/etc/samba/smb.conf");
      await page.get(".dialog form").trigger("submit");
      await flushPromises();
      expect(calls[1]).toMatchObject({
        action: "smb",
        confirmed: true,
        ticket: "one",
        confirmTarget: "/etc/samba/smb.conf",
      });
      expect(page.text()).toContain(messages[locale].result_restored);
      expect(page.find(".dialog input").exists()).toBe(false);
      expect(page.find(".directory input").exists()).toBe(false);
      await page.get(".heading button:last-child").trigger("click");
      await flushPromises();
      expect(page.find(".directory input").exists()).toBe(true);
      failed = true;
      await page.get("button").trigger("click");
      await flushPromises();
      expect(page.find(".directory input").exists()).toBe(false);
      expect(page.findAll(".heading button")).toHaveLength(1);
      expect(page.text()).not.toContain("archive");
      expect(page.text()).toContain(i18n.global.t("forbidden"));
      await page.setProps({ admin: false });
      expect(page.text()).toBe(i18n.global.t("adminOnly"));
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
      document.documentElement.classList.remove("dark");
      i18n.global.locale.value = previous;
    }
  },
);

it("locates exports across pages, filters managed access locally and clears on revocation", async () => {
  const status = {
    state: "managed",
    service: "active",
    entries: [],
    missing: [],
  };
  const data = {
    code: "preview",
    smb: status,
    nfs: status,
    shareRevision: "test",
    exportRevision: "rev",
    references: { complete: true, users: [], groups: [], gids: [], uids: [] },
    shares: Array.from({ length: 21 }, (_, i) => ({
      name: "docs" + i,
      path: "/srv/docs" + i,
      readOnly: true,
      readers: "sam",
      writers: "",
    })),
    exports: [
      {
        path: "/srv/photos",
        clients: [{ address: "192.0.2.5", writable: true }],
      },
    ],
  };
  const request = vi.fn(async (path: string) =>
    Response.json({ data: path === "/api/csrf" ? { csrf: "test" } : data }),
  );
  vi.stubGlobal("fetch", request);
  const page = mount(Shares, {
    props: { admin: true },
    global: {
      plugins: [VueQueryPlugin, i18n],
      provide: { searchTarget: () => "/srv/photos" },
      stubs: { ElDialog: { template: '<div class="dialog"><slot/></div>' } },
    },
  });
  try {
    await flushPromises();
    expect(page.get("[data-search-target='/srv/photos']").text()).toContain(
      "192.0.2.5",
    );
    const [protocol, access] = page.findAll(".resource-list select");
    await protocol!.setValue("NFS");
    await access!.setValue("ro");
    expect(page.find("tbody").exists()).toBe(false);
    await access!.setValue("rw");
    await page.get("input[type=search]").setValue("192.0.2");
    expect(page.findAll("tbody tr")).toHaveLength(1);
    await page.get("tbody button").trigger("click");
    expect(page.get<HTMLInputElement>(".dialog input").element.value).toBe(
      "/srv/photos",
    );
    expect(request).toHaveBeenCalledTimes(2);
    await page.setProps({ admin: false });
    expect(page.find(".dialog input").exists()).toBe(false);
    expect(page.text()).not.toContain("/srv/photos");
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
