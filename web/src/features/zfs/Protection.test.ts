// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Protection from "./Protection.vue";

it("separates historical runs, current copies and sampling and discards stale reads", async () => {
  const locale = i18n.global.locale.value;
  const client = new QueryClient();
  const empty = {
    partial: false,
    failed: [],
    skipped: [],
    cloud: [],
    rows: [],
  };
  const plan = {
    kind: "push",
    timer: "test.timer",
    rules: [],
    active: "readFailed",
    boot: "enabled-runtime",
    at: 2000,
    success: 1000,
    result: "failed",
    match: "unknown",
  };
  const row = {
    dataset: "p/x",
    state: "unknown",
    count: 0,
    copies: [],
    plans: [plan],
    drills: [
      {
        point: "p/x@s",
        result: "verified",
        at: 1000,
        end: 3000,
        current: false,
        readable: true,
        integrity: "none",
        samples: 0,
      },
    ],
  };
  const fetch = vi.fn().mockResolvedValueOnce(
    Response.json({
      data: { ...empty, partial: true, skipped: ["cold"], rows: [row] },
    }),
  );
  vi.stubGlobal("fetch", fetch);
  const page = mount(Protection, {
    global: {
      plugins: [i18n, [VueQueryPlugin, { queryClient: client }]],
      stubs: { RouterLink: true },
    },
  });
  async function refresh(response: Response) {
    fetch.mockResolvedValueOnce(response);
    await page.get("button").trigger("click");
    await flushPromises();
  }
  try {
    expect(page.find("[role=status]").exists()).toBe(true);
    await flushPromises();
    for (const lang of ["zh-CN", "en"] as const) {
      i18n.global.locale.value = lang;
      await flushPromises();
      for (const key of [
        "poFailure",
        "ioFailed",
        "task_enabled-runtime",
        "poEnd",
        "poSuccess",
        "poUnverified",
        "sample_none",
        "drillPast",
        "poMatch_unknown",
      ])
        expect(page.text()).toContain(i18n.global.t(key));
      expect(page.text()).not.toContain(i18n.global.t("sample_verified"));
    }
    await refresh(
      Response.json({ error: { code: "forbidden" } }, { status: 403 }),
    );
    expect(page.get("[role=alert]").text()).toContain(
      i18n.global.t("forbidden"),
    );
    expect(page.text()).not.toContain("p/x");
    await refresh(Response.json({ data: empty }));
    expect(page.text()).toContain(i18n.global.t("empty"));
    for (const [url, init] of fetch.mock.calls) {
      expect(url).toBe("/api/protection");
      expect(init.body).toBeUndefined();
    }
  } finally {
    page.unmount();
    client.clear();
    i18n.global.locale.value = locale;
    vi.unstubAllGlobals();
  }
});

it("keeps excluded goals visible and revokes the editor when admin access ends", async () => {
  const row = {
    dataset: "tank/a",
    identity: "a".repeat(64),
    state: "none",
    count: 0,
    plans: [],
    copies: [],
    drills: [],
    goal: { revision: 2, hours: [1, 2, 3], excluded: true },
    checks: [],
  };
  const fetch = vi.fn().mockResolvedValueOnce(
    Response.json({
      data: {
        rows: [row],
        cloud: [],
        failed: [],
        skipped: [],
        partial: false,
      },
    }),
  );
  vi.stubGlobal("fetch", fetch);
  const page = mount(Protection, {
    props: { admin: true },
    global: {
      plugins: [i18n, [VueQueryPlugin, { queryClient: new QueryClient() }]],
      stubs: {
        RouterLink: true,
        ElDialog: {
          template: "<div class='dialog'><slot/><slot name='footer'/></div>",
        },
      },
    },
  });
  try {
    await flushPromises();
    expect(page.text()).toContain(i18n.global.t("goal_excluded"));
    await page.get("td button").trigger("click");
    expect(page.findAll(".dialog input[type=number]")).toHaveLength(3);
    await page.setProps({ admin: false });
    expect(page.find(".dialog").exists()).toBe(false);
    expect(page.find("td button").exists()).toBe(false);
    expect(fetch).toHaveBeenCalledTimes(1);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
