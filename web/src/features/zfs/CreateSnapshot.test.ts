// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import CreateSnapshot from "./CreateSnapshot.vue";

it("previews the tree, cancels wake, confirms once and restores read-only review", async () => {
  const locale = i18n.global.locale.value;
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const render = () =>
    mount(CreateSnapshot, {
      props: { dataset: "tank" },
      global: { plugins: [i18n] },
    });
  let page = render();
  const click = async (selector: string) => {
    await page.get(selector).trigger("click");
    await flushPromises();
  };
  const primary = ".el-dialog__footer .el-button--primary";
  const respond = (data: object) =>
    fetch
      .mockResolvedValueOnce(Response.json({ data: { csrf: "token" } }))
      .mockResolvedValueOnce(Response.json({ data }));
  const body = () => JSON.parse(fetch.mock.calls.at(-1)![1].body);
  try {
    await click("button");
    const inputs = page.findAll("input");
    expect(inputs[1]!.element.value).toMatch(/^manual-\d{8}-\d{6}$/);
    await inputs[1]!.setValue("manual");
    await inputs[2]!.setValue(true);
    respond({ code: "wake", wake: "ticket", dataset: "tank" });
    await click(primary);
    expect(body()).toEqual({
      dataset: "tank",
      name: "manual",
      recursive: true,
    });
    await click(".el-dialog__footer button");
    expect(fetch).toHaveBeenCalledTimes(2);
    await click("button");
    await page.findAll("input")[1]!.setValue("manual");
    await page.findAll("input")[2]!.setValue(true);
    respond({ code: "wake", wake: "new", dataset: "tank" });
    await click(primary);
    expect(body().wake).toBeUndefined();
    const items = [
      { dataset: "tank", kind: "filesystem", state: "pending" },
      { dataset: "tank/v", kind: "volume", state: "pending" },
    ];
    respond({ code: "preview", receipt: "sealed", items, name: "manual" });
    await click(primary);
    expect(body().wake).toBe("new");
    expect(page.text()).toContain("tank/v@manual");
    expect(page.find("input").exists()).toBe(false);
    document.documentElement.classList.add("dark");
    i18n.global.locale.value = "en";
    await flushPromises();
    expect(page.text()).toContain("ZVOL");
    fetch
      .mockResolvedValueOnce(Response.json({ data: { csrf: "token" } }))
      .mockRejectedValueOnce(new Error());
    await click(primary);
    expect(body()).toEqual({ confirmed: true, receipt: "sealed" });
    expect(page.text()).toContain("Unknown result");
    page.unmount();
    page = render();
    respond({
      code: "reviewed",
      items: items.map((i) => ({ ...i, state: "created" })),
      name: "manual",
    });
    await page.findAll("button")[1]!.trigger("click");
    await flushPromises();
    expect(body()).toEqual({ review: true, receipt: "sealed" });
    expect(page.text()).toContain("Created");
    expect(page.find(primary).exists()).toBe(false);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
    sessionStorage.clear();
    document.documentElement.classList.remove("dark");
    i18n.global.locale.value = locale;
  }
});
