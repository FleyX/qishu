// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi, afterEach } from "vitest";
import { i18n } from "../../i18n";
import Features from "./Features.vue";
const features = {
  id: "9",
  compatibility: "off",
  states: { a: "active", b: "disabled" },
  eligible: true,
};
function setup(...reports: object[]) {
  const fetch = vi.fn(async (path: string) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "test" } });
    const data = reports.shift();
    if (!data) throw new Error();
    return Response.json({ data });
  });
  vi.stubGlobal("fetch", fetch);
  const page = mount(Features, {
    props: { name: "demo" },
    global: { plugins: [i18n] },
  });
  const click = async () => {
    await page.findAll("button").at(-1)!.trigger("click");
    await flushPromises();
  };
  return { page, click, fetch };
}
afterEach(() => vi.unstubAllGlobals());
it.each(["lost", "incomplete", "complete"])(
  "requires fresh confirmation and checks the returned evidence (%s)",
  async (result) => {
    const { page, click, fetch } = setup(
      { code: "scanned", features },
      {
        code: "preview",
        features,
        pools: [{ id: "9", name: "demo", active: true, members: ["wwn-test"] }],
        ticket: "once",
      },
      ...(result === "lost"
        ? []
        : [
            {
              code: "complete",
              features: {
                ...features,
                eligible: false,
                states:
                  result === "complete"
                    ? { a: "active", b: "enabled" }
                    : { a: "active" },
              },
            },
          ]),
    );
    expect(fetch).not.toHaveBeenCalled();
    await click();
    expect(page.text()).toContain("不可撤销");
    await click();
    expect(page.text()).toContain("wwn-test");
    const [name, password] = page.findAll("input");
    await password.setValue("synthetic");
    expect(page.findAll("button").at(-1)!.element.disabled).toBe(true);
    await name.setValue("demo");
    await click();
    expect(page.text()).toContain(
      result === "complete" ? "操作完成" : "结果未知",
    );
    expect(page.find("input").exists()).toBe(false);
    expect(fetch).toHaveBeenCalledTimes(6);
    expect(page.findAll("button")).toHaveLength(1);
    page.unmount();
  },
);
it("preserves compatibility restrictions", async () => {
  const { page, click } = setup({
    code: "scanned",
    features: { ...features, compatibility: "legacy", eligible: false },
  });
  await click();
  expect(page.text()).toContain("legacy");
  expect(page.findAll("button")).toHaveLength(1);
  page.unmount();
});
