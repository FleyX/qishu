// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import RestoreSnapshot from "./RestoreSnapshot.vue";
it("requires L3, cancels a wake and reviews without replay", async () => {
  const locale = i18n.global.locale.value;
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const page = mount(RestoreSnapshot, { global: { plugins: [i18n] } });
  const source = "tank/data@old";
  const info = {
    action: "rollback",
    source,
    target: "",
    written: "200",
    items: [
      { name: source, id: "1", holds: "0", clones: "-" },
      { name: "tank/data@new", id: "2", holds: "0", clones: "-" },
    ],
  };
  const reply = (data: object) =>
    fetch
      .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
      .mockResolvedValueOnce(Response.json({ data }));
  const body = () => JSON.parse(fetch.mock.calls.at(-1)![1].body);
  const click = async (sel = ".el-dialog__footer .el-button--primary") => {
    await page.get(sel).trigger("click");
    await flushPromises();
  };
  try {
    page.vm.open("rollback", source);
    await flushPromises();
    reply({ ...info, code: "wake", wake: "ticket" });
    await click();
    reply({ code: "cancelled" });
    await click(".el-dialog__footer button");
    expect(body()).toEqual({ cancel: true });
    page.vm.open("rollback", source);
    await flushPromises();
    reply({ ...info, code: "preview", receipt: "sealed" });
    await click();
    expect(body()).toEqual({ action: "rollback", source, target: "" });
    expect(page.text()).toContain("tank/data@new");
    document.documentElement.classList.add("dark");
    i18n.global.locale.value = "en";
    await flushPromises();
    expect(page.text()).toContain("permanently deleted");
    const [name, pass] = page.findAll("input");
    await pass!.setValue("private");
    expect(
      page.get(".el-button--primary").attributes("disabled"),
    ).toBeDefined();
    await name!.setValue(source);
    reply({ ...info, code: "unknown" });
    await click();
    expect(body()).toEqual({
      confirmed: true,
      receipt: "sealed",
      confirmName: source,
      password: "private",
    });
    expect(sessionStorage.getItem("zfs.restore.review")).toBe("sealed");
    await click(".el-dialog__footer button");
    reply({ ...info, code: "unknown" });
    await click("button");
    expect(body()).toEqual({ review: true, receipt: "sealed" });
    expect(page.find(".el-button--primary").exists()).toBe(false);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
    sessionStorage.clear();
    i18n.global.locale.value = locale;
    document.documentElement.classList.remove("dark");
  }
});
