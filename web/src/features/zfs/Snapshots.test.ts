// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Snapshots from "./Snapshots.vue";

vi.mock("vue-router", () => ({ useRoute: () => ({ query: {} }) }));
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
    await page.get("summary").trigger("click");
    expect(page.get("details").element.open).toBe(true);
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
