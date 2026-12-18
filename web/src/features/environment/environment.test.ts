// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import Environment from "./Environment.vue";

function adminQuery(): [typeof VueQueryPlugin, { queryClient: QueryClient }] {
  const client = new QueryClient();
  client.setQueryData(["session"], { role: "admin" });
  return [VueQueryPlugin, { queryClient: client }];
}
const tools = [
  "apt",
  "python3",
  "python3-minimal",
  "python3-apt",
  "dpkg",
  "sqv",
  "debian-archive-keyring",
].map((name) => ({
  name,
  category: "optional",
  features: ["packages"],
  state: "ok",
}));
it("distinguishes stale, empty and denied scans", async () => {
  const data = {
    mode: "native",
    system: "linux/test",
    privilege: "ordinary",
    helper: false,
    scannedAt: Date.now(),
    failed: false,
    software: [],
    stale: true,
    resources: [
      {
        name: "smb",
        state: "readonly",
        reason: "observed",
        count: 0,
        dependency: "smbd",
        installed: true,
      },
    ],
  };
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(Response.json({ data }))
    .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
    .mockResolvedValueOnce(
      Response.json({ data: { id: "scan-id" } }, { status: 202 }),
    )
    .mockResolvedValueOnce(
      Response.json({ data: { ...data, resources: [], stale: false } }),
    )
    .mockResolvedValueOnce(
      Response.json({ error: { code: "forbidden" } }, { status: 403 }),
    );
  vi.stubGlobal("fetch", fetch);
  const page = mount(Environment, {
    global: { stubs: { RouterLink: true }, plugins: [adminQuery(), i18n] },
  });
  try {
    expect(page.text()).toContain("正在加载");
    await flushPromises();
    expect(page.findAll("button")).toHaveLength(1);
    expect(page.text()).toContain("已过期");
    expect(page.findAll("td")[1].text()).toBe("0");
    await page.setProps({ diagnostics: true });
    i18n.global.locale.value = "en";
    await flushPromises();
    expect(page.text()).toContain("Helper unavailable");
    await page.get("button").trigger("click");
    await flushPromises();
    expect(fetch).toHaveBeenLastCalledWith(
      "/api/environment",
      expect.objectContaining({
        method: "POST",
        headers: expect.objectContaining({ "X-CSRF-Token": "test" }),
      }),
    );
    expect(page.text()).toContain("scan-id");
    await page.findAll("button")[1].trigger("click");
    await flushPromises();
    expect(page.text()).toContain(i18n.global.t("empty"));
    await page.findAll("button")[1].trigger("click");
    await flushPromises();
    expect(page.get('[role="alert"]').text()).toContain(
      i18n.global.t("forbidden"),
    );
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
    i18n.global.locale.value = "zh-CN";
  }
});

it("offers previews only for supported, confirmed missing tools", async () => {
  const missing = { installed: false, state: "missing", reason: "absent" };
  const data = {
    mode: "native",
    system: "test",
    privilege: "ordinary",
    helper: true,
    scannedAt: Date.now(),
    failed: false,
    software: [
      ...tools,
      ...["zfsutils-linux", "rclone"].map((name) => ({
        name,
        category: "optional",
        features: ["pools"],
        state: "missing",
      })),
    ],
    stale: false,
    resources: [
      { ...missing, name: "timers" },
      { ...missing, name: "zfs" },
      { name: "nfs", state: "unavailable", reason: "unreadable" },
      { ...missing, name: "smb", installed: true },
      { ...missing, name: "rclone" },
    ],
  };
  vi.stubGlobal("fetch", async () => Response.json({ data }));
  const page = mount(Environment, {
    props: { diagnostics: true },
    global: { plugins: [adminQuery(), i18n] },
  });
  try {
    await flushPromises();
    expect(
      page.findAll("tbody button").map((b) => b.text().split(" · ")[1]),
    ).toEqual(["zfsutils-linux", "rclone"]);
    await page.setProps({ diagnostics: false });
    expect(page.findAll("tbody button")).toHaveLength(0);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});

it.each(["zh-CN", "en"] as const)(
  "filters software and preserves keyboard access in %s",
  async (locale) => {
    i18n.global.locale.value = locale;
    document.documentElement.classList.toggle("dark", locale === "en");
    const data = {
      mode: "native",
      system: "test",
      privilege: "ordinary",
      helper: true,
      scannedAt: Date.now(),
      stale: true,
      failed: true,
      resources: [],
      software: [
        {
          name: "smartmontools",
          category: "optional",
          features: ["smart", "temperature"],
          state: "broken",
          version: "7.1",
          checks: [
            { kind: "command", name: "/usr/sbin/smartctl", state: "missing" },
          ],
        },
        {
          name: "systemd",
          category: "base",
          features: ["panel"],
          state: "inactive",
          checks: [
            {
              kind: "service",
              name: "systemd-logind.service",
              state: "inactive",
            },
          ],
        },
      ],
    };
    const fetch = vi.fn(async () => Response.json({ data }));
    vi.stubGlobal("fetch", fetch);
    const page = mount(Environment, {
      attachTo: document.body,
      props: { diagnostics: true },
      global: { plugins: [adminQuery(), i18n] },
    });
    try {
      await flushPromises();
      expect(page.get('[role="alert"]').text()).toContain(
        locale === "en" ? "Rescan failed" : "复扫失败",
      );
      await page
        .findAll("[role=tab]")[0]
        .trigger("keydown", { code: "ArrowRight", key: "ArrowRight" });
      await flushPromises();
      expect(document.activeElement).toBe(
        page.findAll("[role=tab]")[1].element,
      );
      expect(page.findAll("tbody tr")).toHaveLength(2);
      expect(page.text()).toContain("7.1");
      expect(page.text()).toContain(
        locale === "en" ? "Disk temperature" : "磁盘温度",
      );
      await page.get("input").setValue("SMARTCTL");
      expect(page.findAll("tbody tr")).toHaveLength(1);
      expect(page.text()).toContain("1 / 2");
      await page.findAll("select")[0].setValue("base");
      expect(page.text()).toContain(
        locale === "en" ? "No matches" : "没有匹配项",
      );
      await page.get("input").setValue("");
      await page.findAll("select")[1].setValue("inactive");
      expect(page.get("tbody").text()).toContain("systemd");
      expect(fetch).toHaveBeenCalledTimes(1);
    } finally {
      page.unmount();
      document.documentElement.classList.remove("dark");
      vi.unstubAllGlobals();
      i18n.global.locale.value = "zh-CN";
    }
  },
);

it.each(["reader", "observation"])(
  "shows software without changes for %s",
  async (role) => {
    const client = new QueryClient();
    const observing = role === "observation";
    client.setQueryData(["session"], {
      role: observing ? "admin" : "reader",
      observation: observing,
    });
    const data = {
      mode: "native",
      system: "test",
      privilege: "ordinary",
      helper: observing ? true : undefined,
      scannedAt: Date.now(),
      stale: false,
      failed: false,
      resources: [
        {
          name: "rclone",
          state: "missing",
          reason: "absent",
          installed: observing ? false : undefined,
        },
      ],
      software: [
        {
          name: "rclone",
          category: "optional",
          features: ["cloud"],
          state: "missing",
        },
      ],
    };
    vi.stubGlobal("fetch", async () => Response.json({ data }));
    const page = mount(Environment, {
      props: { diagnostics: true },
      global: { plugins: [[VueQueryPlugin, { queryClient: client }], i18n] },
    });
    try {
      await flushPromises();
      expect(page.findAll("button")).toHaveLength(1);
      await page.findAll("[role=tab]")[1].trigger("click");
      await flushPromises();
      expect(page.text()).toContain("云同步");
      expect(page.findAll("tbody button")).toHaveLength(0);
      expect(page.find("details").exists()).toBe(observing);
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
    }
  },
);

it.each([
  { stale: true, failed: false, age: 0 },
  { stale: false, failed: false, age: 301000 },
  { stale: true, failed: true, age: 0 },
])(
  "blocks previews on both tabs for a cached snapshot %o",
  async ({ stale, failed, age }) => {
    const client = new QueryClient({
      defaultOptions: { queries: { staleTime: Infinity } },
    });
    const session = { role: "admin", username: "owner" };
    client.setQueryData(["session"], session);
    client.setQueryData(["environment", session], {
      mode: "native",
      system: "test",
      privilege: "ordinary",
      helper: true,
      scannedAt: Date.now() - age,
      stale,
      failed,
      resources: [
        {
          name: "rclone",
          state: "missing",
          reason: "absent",
          installed: false,
        },
      ],
      software: [
        {
          name: "rclone",
          category: "optional",
          features: ["cloud"],
          state: "missing",
          checks: [],
        },
      ],
    });
    const fetch = vi.fn();
    vi.stubGlobal("fetch", fetch);
    const page = mount(Environment, {
      props: { diagnostics: true },
      global: { plugins: [[VueQueryPlugin, { queryClient: client }], i18n] },
    });
    try {
      await flushPromises();
      expect(page.get("tbody").text()).toContain("Rclone");
      expect(page.find("tbody button").exists()).toBe(false);
      expect(page.text()).toContain(i18n.global.t("expiredScan"));
      if (failed)
        expect(page.get('[role="alert"]').text()).toContain("复扫失败");
      await page.findAll("[role=tab]")[1].trigger("click");
      await flushPromises();
      expect(page.get("tbody").text()).toContain("rclone");
      expect(page.find("tbody button").exists()).toBe(false);
      expect(fetch).not.toHaveBeenCalled();
    } finally {
      page.unmount();
      client.clear();
      vi.unstubAllGlobals();
    }
  },
);

it("selects eligible missing packages once across features", async () => {
  const calls: unknown[] = [];
  const data = {
    mode: "native",
    system: "test",
    privilege: "ordinary",
    helper: true,
    scannedAt: Date.now(),
    failed: false,
    stale: false,
    resources: [
      { name: "smb", installed: false, state: "missing", reason: "absent" },
    ],
    software: [
      ...tools,
      ...["samba", "smartmontools", "bsdutils"].map((name) => ({
        name,
        state: "missing",
        category: "optional",
        features: ["smart", "temperature"],
      })),
    ],
  };
  vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "test" } });
    if (init.body) {
      calls.push(JSON.parse(String(init.body)));
      return Response.json({ error: { code: "busy" } }, { status: 409 });
    }
    return Response.json({ data });
  });
  const page = mount(Environment, {
    props: { diagnostics: true },
    global: { plugins: [adminQuery(), i18n] },
  });
  try {
    await flushPromises();
    await page.findAll("[role=tab]")[1].trigger("click");
    await flushPromises();
    const boxes = page.findAll("tbody input[type=checkbox]");
    expect(boxes).toHaveLength(2);
    expect(page.text()).toContain(i18n.global.t("installManual"));
    await boxes[0].setValue(true);
    await page
      .findAll("button")
      .find((b) => b.text() === i18n.global.t("installAll"))!
      .trigger("click");
    expect(
      boxes.every((box) => (box.element as HTMLInputElement).checked),
    ).toBe(true);
    await page
      .findAll("button")
      .find((b) => b.text().includes("(2)"))!
      .trigger("click");
    await flushPromises();
    expect(calls).toEqual([{ action: "install", names: ["smart", "smb"] }]);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
