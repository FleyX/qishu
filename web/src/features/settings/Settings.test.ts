// @vitest-environment jsdom
import { VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import Settings from "./Settings.vue";

it("retains the draft, requires renewed confirmation and hides denied history", async () => {
  const policy = {
    idleSeconds: 60,
    lifetimeSeconds: 600,
    failureLimit: 5,
    historyLimit: 20,
  };
  const data = { revision: "a", writable: true, policy, history: [] };
  const ok = (data: unknown) => Response.json({ data });
  const fail = (code: string, status: number) =>
    Response.json({ error: { code } }, { status });
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(ok(data))
    .mockResolvedValueOnce(ok({ csrf: "token" }))
    .mockResolvedValueOnce(fail("settings_conflict", 409))
    .mockResolvedValueOnce(
      ok({ ...data, revision: "b", policy: { ...policy, failureLimit: 3 } }),
    )
    .mockResolvedValueOnce(ok({ csrf: "token" }))
    .mockResolvedValueOnce(ok({ status: "ok" }))
    .mockResolvedValueOnce(
      ok({
        ...data,
        revision: "c",
        policy: { ...policy, failureLimit: 8 },
        history: [{ id: "ABCDEFGHIJ", createdAt: 100, policy }],
      }),
    )
    .mockResolvedValueOnce(fail("forbidden", 403));
  vi.stubGlobal("fetch", fetch);
  const page = mount(Settings, { global: { plugins: [VueQueryPlugin, i18n] } });
  try {
    expect(page.text()).toContain("正在加载");
    await flushPromises();
    expect(page.text()).toContain("暂无记录");
    await page.get("#failureLimit").setValue("8");
    const submit = async () => {
      await page.get('input[type="checkbox"]').setValue(true);
      await page.get("form").trigger("submit");
      await flushPromises();
    };
    await submit();
    expect(page.text()).toContain("配置已变化");
    expect((page.get("#failureLimit").element as HTMLInputElement).value).toBe(
      "8",
    );
    expect(
      (page.get('input[type="checkbox"]').element as HTMLInputElement).checked,
    ).toBe(false);
    await submit();
    expect(JSON.parse(fetch.mock.calls[5][1].body)).toMatchObject({
      revision: "a",
      overwrite: "b",
      policy: { failureLimit: 8 },
    });
    expect(page.text()).toContain("设置已生效");
    i18n.global.locale.value = "en";
    document.documentElement.classList.add("dark");
    await page.get("td button").trigger("click");
    expect(page.text()).toContain("Retype version ABCDEFGHIJ");
    expect(
      page.get("button[type=submit]").attributes("disabled"),
    ).toBeDefined();
    await page.get("button").trigger("click");
    await flushPromises();
    expect(page.get('[role="alert"]').text()).toContain("Access denied");
    expect(page.find("form").exists()).toBe(false);
    expect(page.text()).not.toContain("ABCDEFGHIJ");
  } finally {
    page.unmount();
    document.documentElement.classList.remove("dark");
    i18n.global.locale.value = "zh-CN";
    vi.unstubAllGlobals();
  }
});

it.each(["changed", "deleted"])(
  "blocks a stale restore when history is %s",
  async (kind) => {
    const policy = {
      idleSeconds: 60,
      lifetimeSeconds: 600,
      failureLimit: 5,
      historyLimit: 20,
    };
    const version = {
      id: "ABCDEFGHIJ",
      createdAt: 100,
      policy: { ...policy, failureLimit: 8 },
    };
    const data = { revision: "a", writable: true, policy, history: [version] };
    const fetch = vi
      .fn()
      .mockResolvedValueOnce(Response.json({ data }))
      .mockResolvedValueOnce(Response.json({ data: { csrf: "token" } }))
      .mockResolvedValueOnce(
        Response.json(
          { error: { code: "settings_conflict" } },
          { status: 409 },
        ),
      )
      .mockResolvedValueOnce(
        Response.json({
          data: {
            ...data,
            revision: "b",
            history: kind === "deleted" ? [] : [{ ...version, policy }],
          },
        }),
      );
    vi.stubGlobal("fetch", fetch);
    const page = mount(Settings, {
      global: { plugins: [VueQueryPlugin, i18n] },
    });
    try {
      await flushPromises();
      await page.get("td button").trigger("click");
      await page.get('.strong input[type="text"]').setValue(version.id);
      await page.get('input[type="password"]').setValue("synthetic");
      await page.get('input[type="checkbox"]').setValue(true);
      await page.get("form").trigger("submit");
      await flushPromises();
      expect(JSON.parse(fetch.mock.calls[2][1].body)).toMatchObject({
        revision: "a",
        restore: version.id,
        policy: version.policy,
      });
      expect(page.text()).toContain("重新预览");
      expect(page.find('input[type="checkbox"]').exists()).toBe(false);
      await page.get("form").trigger("submit");
      expect(fetch).toHaveBeenCalledTimes(4);
      if (kind === "changed") {
        await page.get("td button").trigger("click");
        expect(
          (page.get("#failureLimit").element as HTMLInputElement).value,
        ).toBe("5");
        expect(
          (page.get('input[type="checkbox"]').element as HTMLInputElement)
            .checked,
        ).toBe(false);
      } else expect(page.find("td button").exists()).toBe(false);
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
    }
  },
);

it("requires L3, shows the new URL and confirms only after reading pending settings", async () => {
  const policy = {
    idleSeconds: 60,
    lifetimeSeconds: 600,
    failureLimit: 5,
    historyLimit: 20,
  };
  const access = {
    listen: "127.0.0.1:7380",
    trustedNetworks: [],
    trustedProxies: [],
  };
  const data = { revision: "a", writable: true, policy, access, history: [] };
  const pending = {
    id: "trial",
    seconds: 117,
    policy,
    access: { ...access, listen: "127.0.0.1:8380" },
  };
  const fetch = vi.fn();
  for (const item of [
    data,
    { csrf: "token" },
    { status: "pending", pending },
    { ...data, writable: false, pending },
    { csrf: "token" },
    { status: "ok" },
    { ...data, revision: "b", access: pending.access },
  ])
    fetch.mockResolvedValueOnce(Response.json({ data: item }));
  vi.stubGlobal("fetch", fetch);
  const page = mount(Settings, { global: { plugins: [VueQueryPlugin, i18n] } });
  try {
    await flushPromises();
    await page.get("#listen").setValue(pending.access.listen);
    await page.get('input[type="checkbox"]').setValue(true);
    expect(
      page.get('button[type="submit"]').attributes("disabled"),
    ).toBeDefined();
    await page
      .get('.strong input[type="text"]')
      .setValue(pending.access.listen);
    await page.get('input[type="password"]').setValue("synthetic");
    await page.get("form").trigger("submit");
    await flushPromises();
    expect(JSON.parse(fetch.mock.calls[2][1].body)).toMatchObject({
      confirmListen: pending.access.listen,
      access: pending.access,
      password: "synthetic",
    });
    expect(page.get("a").attributes("href")).toContain(
      "127.0.0.1:8380/settings",
    );
    expect(page.text()).toContain("120 秒内通过新路径确认");
    expect(page.text()).toContain("通过命令行修复");
    expect(page.get('[role="status"]').text()).toContain("117");
    expect(page.findAll("button")).toHaveLength(1);
    await page.get("button").trigger("click");
    await flushPromises();
    await page.findAll("button")[1]!.trigger("click");
    await flushPromises();
    expect(fetch.mock.calls[5][0]).toContain("settings/confirm");
    expect(JSON.parse(fetch.mock.calls[5][1].body)).toEqual({ id: "trial" });
    expect(page.text()).toContain("设置已生效");
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});

it.each(["127.0.0.1:8380", "[::]:8380"])(
  "does not reuse proxy origin for direct HTTPS %s",
  async (listen) => {
    const policy = {
      idleSeconds: 60,
      lifetimeSeconds: 600,
      failureLimit: 5,
      historyLimit: 20,
    };
    const access = {
      listen: "127.0.0.1:7380",
      trustedNetworks: [],
      trustedProxies: ["127.0.0.1/32"],
    };
    const pending = {
      id: "trial",
      seconds: 100,
      policy,
      access: { ...access, listen, trustedProxies: [] },
    };
    const data = {
      policy,
      access,
      revision: "a",
      history: [],
      writable: false,
      pending,
    };
    vi.stubGlobal(
      "fetch",
      vi
        .fn()
        .mockResolvedValueOnce(Response.json({ data }))
        .mockRejectedValueOnce(new Error()),
    );
    const page = mount(Settings, {
      global: { plugins: [VueQueryPlugin, i18n] },
    });
    try {
      await flushPromises();
      if (listen.startsWith("[")) {
        expect(page.find("a").exists()).toBe(false);
        expect(page.text()).toContain("https://IP:8380/settings");
      } else
        expect(page.get("a").attributes("href")).toBe(
          "https://127.0.0.1:8380/settings",
        );
      await page.get("button").trigger("click");
      await flushPromises();
      expect(page.text()).toContain("访问配置待确认");
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
    }
  },
);

it("rejects incomplete, unexpected and forbidden export responses without downloading", async () => {
  const policy = {
    idleSeconds: 60,
    lifetimeSeconds: 600,
    failureLimit: 5,
    historyLimit: 20,
  };
  const sampling = {
    activeSeconds: 10,
    idleSeconds: 120,
    retentionDays: 30,
    historyDisabled: true,
  };
  const ok = (data: unknown) => Response.json({ data });
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(
      ok({ revision: "a", writable: false, policy, history: [] }),
    )
    .mockResolvedValueOnce(ok(null))
    .mockResolvedValueOnce(
      ok({ version: 1, policy, sampling: { ...sampling, token: "synthetic" } }),
    )
    .mockResolvedValueOnce(
      Response.json({ error: { code: "forbidden" } }, { status: 403 }),
    );
  vi.stubGlobal("fetch", fetch);
  const createObjectURL = vi.fn();
  vi.stubGlobal(
    "URL",
    Object.assign(class extends URL {}, { createObjectURL }),
  );
  const page = mount(Settings, { global: { plugins: [VueQueryPlugin, i18n] } });
  try {
    await flushPromises();
    expect(page.text()).toContain("仅本机停服恢复");
    expect(page.text()).toContain("恢复私钥由管理员离线保管");
    expect(page.text()).toContain("恢复后所有会话失效");
    const button = page
      .findAll("button")
      .find((b) => b.text() === i18n.global.t("downloadSettings"))!;
    for (const code of [
      "invalid_response",
      "invalid_response",
      "forbidden",
    ] as const) {
      await button.trigger("click");
      await flushPromises();
      expect(page.text()).toContain(i18n.global.t(code));
      expect(createObjectURL).not.toHaveBeenCalled();
    }
    expect(fetch.mock.calls[1][0]).toBe("/api/settings/export");
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
