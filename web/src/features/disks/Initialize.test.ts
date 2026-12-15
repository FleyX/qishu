// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Initialize from "./Initialize.vue";
it("requires a disk-specific confirmation and never retries a lost write", async () => {
  const data = (data: object) => Response.json({ data });
  const csrf = () => data({ csrf: "synthetic" });
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(csrf())
    .mockResolvedValueOnce(
      data({ code: "preview", ticket: "test", signatures: ["sdb1 · ext4"] }),
    )
    .mockResolvedValueOnce(csrf())
    .mockRejectedValueOnce(new Error())
    .mockResolvedValueOnce(csrf())
    .mockResolvedValueOnce(data({ code: "blank" }));
  vi.stubGlobal("fetch", fetch);
  const page = mount(Initialize, {
    props: { name: "sdb", target: "digest" },
    global: { plugins: [i18n] },
  });
  try {
    expect(fetch).not.toHaveBeenCalled();
    await page.get("button").trigger("click");
    await flushPromises();
    expect(page.text()).toContain("sdb1 · ext4");
    const [name, password] = page.findAll("input");
    await password.setValue("test");
    await name.setValue("sdc");
    const submit = page.findAll("button")[1];
    expect(submit.element.disabled).toBe(true);
    await name.setValue("sdb");
    await submit.trigger("click");
    await flushPromises();
    expect(page.get("[role=alert]").text()).toContain("结果未知");
    expect(page.find("input").exists()).toBe(false);
    expect(fetch).toHaveBeenCalledTimes(4);
    expect(JSON.parse(fetch.mock.calls[3][1].body).change).toEqual({
      name: "sdb",
      target: "digest",
      allowWake: true,
      confirmed: true,
      ticket: "test",
    });
    await page.get("button").trigger("click");
    await flushPromises();
    expect(page.text()).toContain("未检测到签名");
    expect(JSON.parse(fetch.mock.calls[5][1].body).change.confirmed).toBe(
      false,
    );
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});

it("aborts the initialization POST on unmount", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
    .mockImplementationOnce(() => new Promise(() => {}));
  vi.stubGlobal("fetch", fetch);
  try {
    const page = mount(Initialize, {
      props: { name: "sda", target: "digest" },
      global: { plugins: [i18n] },
    });
    await page.get("button").trigger("click");
    await flushPromises();
    const signal = fetch.mock.calls[1][1].signal;
    expect(signal.aborted).toBe(false);
    page.unmount();
    expect(signal.aborted).toBe(true);
  } finally {
    vi.unstubAllGlobals();
  }
});
