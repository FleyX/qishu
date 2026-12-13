// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import DeleteDataset from "./DeleteDataset.vue";

it("binds confirmation to the preview and only reads after a disconnect", async () => {
  const name = "tank/data";
  const requests: Record<string, unknown>[] = [];
  vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "token" } });
    const body = JSON.parse(String(init.body));
    requests.push(body);
    if (body.confirmed) throw new Error();
    return Response.json({
      data: {
        code: body.review ? "ok" : "preview",
        version: "v",
        receipt: "opaque",
        items: [
          {
            name,
            id: "2",
            kind: "filesystem",
            used: "4",
            state: "ready",
            clones: "-",
            origin: "-",
          },
        ],
      },
    });
  });
  const page = mount(DeleteDataset, {
    global: { plugins: [i18n] },
    attachTo: document.body,
  });
  try {
    page.vm.open(name);
    await flushPromises();
    const submit = () =>
      page.get(".el-dialog__footer button:last-child").trigger("click");
    await submit();
    await flushPromises();
    expect(requests).toEqual([{ name, recursive: false }]);
    await page.get("input[type=text]").setValue(name);
    await page.get("input[type=password]").setValue("synthetic");
    await page.get(".confirm input[type=checkbox]").setValue(true);
    await submit();
    await flushPromises();
    expect(requests[1]).toMatchObject({
      name,
      confirmed: true,
      version: "v",
      confirmName: name,
    });
    expect(sessionStorage.getItem("zfs.delete.review")).not.toContain(
      "synthetic",
    );
    expect(sessionStorage.getItem("zfs.delete.review")).toBe("opaque");
    await page.get("button").trigger("click");
    await flushPromises();
    expect(requests[2]).toEqual({ review: "opaque" });
    expect(sessionStorage.getItem("zfs.delete.review")).toBeNull();
  } finally {
    page.unmount();
    sessionStorage.clear();
    vi.unstubAllGlobals();
  }
});

it("discards pending evidence without sending another request", async () => {
  const key = "zfs.delete.review";
  sessionStorage.setItem(key, "opaque");
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const page = mount(DeleteDataset, { global: { plugins: [i18n] } });
  try {
    await page.findAll("button").at(1)?.trigger("click");
    expect(sessionStorage.getItem(key)).toBeNull();
    expect(fetch).not.toHaveBeenCalled();
    page.vm.open("tank/other");
    await flushPromises();
    expect(
      page.get(".el-dialog__footer button:last-child").attributes("disabled"),
    ).toBeUndefined();
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
    sessionStorage.clear();
  }
});

it("recovers each unknown object after refresh without replaying deletion", async () => {
  const key = "zfs.delete.review";
  sessionStorage.setItem(key, "opaque");
  const calls: unknown[] = [];
  vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "token" } });
    calls.push(JSON.parse(String(init.body)));
    return Response.json({
      data: {
        code: "unavailable",
        items: ["tank/data", "tank/data@s"].map((name) => ({
          name,
          state: "unknown",
        })),
      },
    });
  });
  const page = mount(DeleteDataset, {
    global: { plugins: [i18n] },
    attachTo: document.body,
  });
  try {
    await page.get("button").trigger("click");
    await flushPromises();
    expect(calls).toEqual([{ review: "opaque" }]);
    const items = page.findAll("li").map((item) => item.text());
    expect(items).toHaveLength(2);
    expect(items[0]).toContain("tank/data");
    expect(items[1]).toContain("tank/data@s");
    for (const item of items) expect(item).toContain(i18n.global.t("unknown"));
    expect(page.find("input[type=password]").exists()).toBe(false);
    expect(sessionStorage.getItem(key)).toBe("opaque");
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
    sessionStorage.clear();
  }
});
