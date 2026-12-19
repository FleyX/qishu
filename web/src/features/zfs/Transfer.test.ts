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
  const page = mount(Transfer, {
    global: { plugins: [i18n] },
  });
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
  const page = mount(Transfer, {
    props: { target: "demo" },
    global: { plugins: [i18n] },
  });
  try {
    await page.get("button").trigger("click");
    await flushPromises();
    expect(page.text()).toContain("挂载点冲突");
    expect(page.text()).not.toContain("other");
    expect(page.findAll("button")).toHaveLength(1);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});

it("requires the complete pool inventory and exact name before destruction", async () => {
  const pools = [
    {
      name: "demo",
      id: "9",
      active: true,
      readonly: "off",
      members: ["wwn-test"],
    },
  ];
  const scope = {
    size: "100",
    allocated: "10",
    datasets: ["demo", "demo/sub"],
    snapshots: ["demo/sub@before"],
  };
  const requests: Record<string, unknown>[] = [];
  const fetch = vi.fn(async (path: string, init: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "test" } });
    const body = JSON.parse(String(init.body));
    requests.push(body);
    if (body.confirmed) throw new Error();
    return Response.json({
      data:
        body.mode === "scan"
          ? { code: "scanned", pools }
          : {
              code: "preview",
              pools,
              ticket: "once",
              scope: requests.length === 2 ? undefined : scope,
            },
    });
  });
  vi.stubGlobal("fetch", fetch);
  const page = mount(Transfer, {
    props: { target: "demo" },
    global: { plugins: [i18n] },
  });
  try {
    async function click(i: number) {
      await page.findAll("button")[i].trigger("click");
      await flushPromises();
    }
    await click(0);
    await click(1);
    expect(page.find("input").exists()).toBe(false);
    await click(0);
    await click(1);
    expect(page.text()).toContain("demo/sub@before");
    expect(page.text()).toContain("100 字节");
    const [name, password] = page.findAll("input");
    await name.setValue("demo ");
    await password.setValue("synthetic");
    expect(page.findAll("button")[2].attributes("disabled")).toBeDefined();
    await name.setValue("demo");
    await click(2);
    expect(requests[4]).toEqual({
      mode: "destroy",
      name: "demo",
      id: "9",
      confirmed: true,
      ticket: "once",
      confirmName: "demo",
      password: "synthetic",
    });
    expect(requests).toHaveLength(5);
    expect(page.emitted("refresh")).toBeUndefined();
    expect(page.text()).toContain("结果未知");
    expect(page.find("input").exists()).toBe(false);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
