// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Snapshots from "./Snapshots.vue";

vi.mock("vue-router", () => ({
  useRoute: () => ({ query: {} }),
  useRouter: () => ({ replace: vi.fn() }),
}));
it("distinguishes incomplete reads and consumes wake permission only on confirmation", async () => {
  const client = new QueryClient();
  const locale = i18n.global.locale.value;
  const skipped = [{ pool: "cold", ticket: "one" }];
  const item = {
    name: "cold/data@sample",
    dataset: "cold/data",
    used: 0,
    createdAt: 1000,
    origin: "unknown",
  };
  const response = (values: object) =>
    Response.json({
      data: {
        mode: "native",
        available: true,
        items: [],
        failed: [],
        skipped: [],
        ...values,
      },
    });
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(response({ skipped, failed: ["bad"] }));
  vi.stubGlobal("fetch", fetch);
  const page = mount(Snapshots, {
    props: { admin: false },
    global: { plugins: [i18n, [VueQueryPlugin, { queryClient: client }]] },
  });
  async function refresh(value: Response) {
    fetch.mockResolvedValueOnce(value);
    await page.get("button").trigger("click");
    await flushPromises();
  }
  try {
    expect(page.text()).toContain(i18n.global.t("fetching"));
    await flushPromises();
    expect(page.text()).toContain("bad");
    expect(page.text()).toContain("cold");
    expect(page.findAll("button")).toHaveLength(1);
    expect(page.text()).not.toContain(i18n.global.t("snapshotEmpty"));
    fetch.mockResolvedValueOnce(response({ skipped }));
    await page.setProps({ admin: true });
    await flushPromises();
    const open = async () => {
      await page.findAll("button")[1]!.trigger("click");
      await flushPromises();
    };
    await open();
    await page.get(".el-dialog__footer button").trigger("click");
    expect(fetch).toHaveBeenCalledTimes(2);
    await open();
    fetch
      .mockResolvedValueOnce(Response.json({ data: { csrf: "token" } }))
      .mockResolvedValueOnce(response({ items: [item] }));
    await page.get(".el-dialog__footer .el-button--primary").trigger("click");
    await flushPromises();
    expect(JSON.parse(fetch.mock.calls[3]![1].body)).toEqual({
      pool: "cold",
      ticket: "one",
      allowWake: true,
    });
    await page.get(".detail").trigger("click");
    expect(page.find(".el-drawer").exists()).toBe(true);
    expect(page.text()).toContain("归属未知");
    document.documentElement.classList.add("dark");
    i18n.global.locale.value = "en";
    await flushPromises();
    expect(page.text()).toContain("Unknown origin");
    await refresh(response({}));
    expect(page.text()).toContain("No snapshots");
    expect(fetch.mock.calls[4]![1].body).toBeUndefined();
    await refresh(response({ available: false }));
    expect(page.text()).toContain("Snapshots unavailable");
    await refresh(
      Response.json({ error: { code: "forbidden" } }, { status: 403 }),
    );
    expect(page.text()).toContain(i18n.global.t("forbidden"));
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
    i18n.global.locale.value = locale;
    document.documentElement.classList.remove("dark");
  }
});

it("allows only read-only recovery for admins after a failed inventory fetch", async () => {
  const client = new QueryClient();
  sessionStorage.setItem("zfs.snapshot.review", "sealed");
  const failed = () =>
    Response.json({ error: { code: "unavailable" } }, { status: 503 });
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(failed())
    .mockResolvedValueOnce(failed())
    .mockResolvedValueOnce(Response.json({ data: { csrf: "token" } }))
    .mockResolvedValueOnce(
      Response.json({
        data: {
          code: "unavailable",
          name: "manual",
          items: [{ dataset: "tank", kind: "filesystem", state: "unknown" }],
        },
      }),
    );
  vi.stubGlobal("fetch", fetch);
  const page = mount(Snapshots, {
    props: { admin: false },
    global: { plugins: [i18n, [VueQueryPlugin, { queryClient: client }]] },
  });
  try {
    await flushPromises();
    expect(page.text()).not.toContain(i18n.global.t("sc_review"));
    await page.setProps({ admin: true });
    await flushPromises();
    expect(page.text()).toContain(i18n.global.t("snapshotError"));
    expect(page.text()).not.toContain(i18n.global.t("sc_create"));
    const review = page
      .findAll("button")
      .find((b) => b.text() === i18n.global.t("sc_review"));
    await review!.trigger("click");
    await flushPromises();
    expect(JSON.parse(fetch.mock.calls[3]![1].body)).toEqual({
      review: true,
      receipt: "sealed",
    });
    expect(page.text()).toContain("tank@manual");
    expect(page.find(".el-dialog__footer .el-button--primary").exists()).toBe(
      false,
    );
  } finally {
    page.unmount();
    client.clear();
    sessionStorage.clear();
    vi.unstubAllGlobals();
  }
});

it("combines date, dataset, origin and name without waking pools or carrying hidden selection", async () => {
  const client = new QueryClient();
  const items = Array.from({ length: 240 }, (_, i) => ({
    name: "tank/" + (i % 2 ? "docs" : "photos") + "@daily-" + i,
    dataset: i % 2 ? "tank/docs" : "tank/photos",
    origin: i % 3 ? "qishu" : "external",
    createdAt: new Date(2026, 0, 1 + Math.floor(i / 2), 23, 59).getTime(),
    used: i,
  }));
  const fetch = vi.fn().mockResolvedValueOnce(
    Response.json({
      data: {
        mode: "native",
        available: true,
        items,
        failed: ["badpool"],
        skipped: [{ pool: "coldpool", ticket: "sealed" }],
      },
    }),
  );
  vi.stubGlobal("fetch", fetch);
  const page = mount(Snapshots, {
    props: { admin: true },
    global: { plugins: [i18n, [VueQueryPlugin, { queryClient: client }]] },
  });
  try {
    await flushPromises();
    const [dataset, range, origin, sort] = page.findAll(".conditions select");
    expect(page.findAll("tbody tr")).toHaveLength(20);
    await page.get("tbody input").setValue(true);
    await dataset!.setValue("tank/photos");
    expect(page.find("tbody input:checked").exists()).toBe(false);
    await page.get("input[type=search]").setValue("DAILY");
    await origin!.setValue("external");
    await sort!.setValue("used");
    expect(page.get(".detail").text()).toBe("tank/photos@daily-234");
    await page.get("tbody input").setValue(true);
    await page.get(".pager select").setValue("2");
    expect(page.find("tbody input:checked").exists()).toBe(false);
    expect(page.find(".el-button--danger").exists()).toBe(false);
    await range!.setValue("custom");
    const [from, to] = page.findAll("input[type=date]");
    await from!.setValue("2026-01-04");
    await to!.setValue("2026-01-07");
    expect(page.findAll(".detail").map((el) => el.text())).toEqual([
      "tank/photos@daily-12",
      "tank/photos@daily-6",
    ]);
    await to!.setValue("2026-01-01");
    expect(page.find(".conditions [role=alert]").exists()).toBe(true);
    expect(page.find("tbody").exists()).toBe(false);
    expect(page.text()).toContain("coldpool");
    expect(page.text()).toContain("badpool");
    await page.get(".conditions button").trigger("click");
    expect(page.findAll("tbody tr")).toHaveLength(20);
    expect(page.find("input[type=date]").exists()).toBe(false);
    expect(fetch).toHaveBeenCalledTimes(1);
  } finally {
    page.unmount();
    client.clear();
    vi.unstubAllGlobals();
  }
});
