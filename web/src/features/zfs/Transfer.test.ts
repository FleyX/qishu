// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Transfer from "./Transfer.vue";
it("only scans on demand and consumes the selected mode once on disconnect", async () => {
  const pools = [
    { name: "demo", id: "123", active: false, members: ["wwn-test"] },
  ];
  const response = (data: object) => Response.json({ data });
  const csrf = () => response({ csrf: "test" });
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(csrf())
    .mockResolvedValueOnce(response({ code: "scanned", pools }))
    .mockResolvedValueOnce(csrf())
    .mockResolvedValueOnce(response({ code: "preview", ticket: "once", pools }))
    .mockResolvedValueOnce(csrf())
    .mockRejectedValueOnce(new Error());
  vi.stubGlobal("fetch", fetch);
  const page = mount(Transfer, { global: { plugins: [i18n] } });
  try {
    expect(fetch).not.toHaveBeenCalled();
    for (const i of [0, 3, 2]) {
      await page.findAll("button")[i].trigger("click");
      await flushPromises();
    }
    expect(JSON.parse(fetch.mock.calls[5][1].body)).toEqual({
      mode: "temporary",
      name: "demo",
      id: "123",
      allowWake: true,
      ticket: "once",
      confirmed: true,
    });
    expect(page.text()).toContain("结果未知");
    expect(page.findAll("button")).toHaveLength(1);
    expect(fetch).toHaveBeenCalledTimes(6);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});

it("shows conflicts without offering a blocked operation", async () => {
  const pools = [
    {
      name: "demo",
      id: "123",
      active: true,
      members: ["wwn-test"],
      dependency: "mounted",
    },
    {
      name: "other",
      id: "456",
      active: false,
      members: ["wwn-next"],
      dependency: "tasks",
    },
  ];
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
      .mockResolvedValueOnce(
        Response.json({ data: { code: "scanned", pools } }),
      ),
  );
  const page = mount(Transfer, { global: { plugins: [i18n] } });
  try {
    await page.get("button").trigger("click");
    await flushPromises();
    expect(page.text()).toContain("挂载点冲突");
    expect(page.text()).toContain("任务或服务依赖");
    expect(page.findAll("button")).toHaveLength(1);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
