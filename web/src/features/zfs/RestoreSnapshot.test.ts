// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi, afterEach } from "vitest";
import { i18n } from "../../i18n";
import RestoreSnapshot from "./RestoreSnapshot.vue";
it.each(["rollback", "delete"] as const)(
  "%s requires L3, cancels a preview and reviews without replay",
  async (action) => {
    const locale = i18n.global.locale.value;
    const fetch = vi.fn();
    vi.stubGlobal("fetch", fetch);
    const page = mount(RestoreSnapshot, { global: { plugins: [i18n] } });
    const source = "tank/data@old";
    const info = {
      action,
      source,
      target: "",
      written: "200",
      ...(action === "delete" ? { additional: ["tank/data@new"] } : {}),
      items: [
        { name: source, id: "1", tx: 1, holds: "0", clones: "-" },
        { name: "tank/data@new", id: "2", tx: 2, holds: "0", clones: "-" },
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
      page.vm.open(action, source, info.additional);
      await flushPromises();
      reply({
        ...info,
        code: "preview",
        receipt: "first",
      });
      await click();
      reply({ code: "cancelled" });
      await click(".el-dialog__footer button");
      expect(body()).toEqual({ cancel: true });
      page.vm.open(action, source, info.additional);
      await flushPromises();
      reply({ ...info, code: "preview", receipt: "sealed" });
      await click();
      expect(body()).toEqual({
        action,
        source,
        target: "",
        ...(action === "delete"
          ? { additional: info.additional, recursive: false }
          : {}),
      });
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
  },
);

const source = "tank/data@old";
const child = "tank/data/sub@old";
const grandchild = "tank/data/sub/vol@old";
const batch = ["tank/data@new", "tank/other@old"];
function impact(name: string, index: number) {
  return {
    name,
    id: String(index + 1),
    tx: 10,
    holds: "0",
    clones: "-",
    replica: false,
    deferred: false,
  };
}
afterEach(() => {
  vi.unstubAllGlobals();
  sessionStorage.clear();
});
async function preview(recursive: boolean, names: string[], overrides = {}) {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const page = mount(RestoreSnapshot, { global: { plugins: [i18n] } });
  const reply = (data: object) =>
    fetch
      .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
      .mockResolvedValueOnce(Response.json({ data }));
  const click = async () => {
    await page.get(".el-dialog__footer .el-button--primary").trigger("click");
    await flushPromises();
  };
  const spec = {
    action: "delete",
    source,
    target: "",
    recursive,
    additional: recursive ? [] : batch,
  };
  page.vm.open("delete", source, spec.additional, recursive);
  await flushPromises();
  reply({
    ...spec,
    code: "preview",
    receipt: "sealed",
    items: names.map(impact),
    ...overrides,
  });
  await click();
  expect(JSON.parse(fetch.mock.calls.at(-1)![1].body)).toEqual(spec);
  const confirm = async (data: object) => {
    const [name, pass] = page.findAll("input");
    await name!.setValue(source);
    await pass!.setValue("test");
    reply(data);
    await click();
    expect(JSON.parse(fetch.mock.calls.at(-1)![1].body)).toEqual({
      confirmed: true,
      receipt: "sealed",
      confirmName: source,
      password: "test",
    });
  };
  return { page, confirm, spec };
}
it.each([
  {
    recursive: false,
    names: [source, ...batch],
    response: { code: "unknown", action: "", source: "", target: "" },
  },
  {
    recursive: true,
    names: [source, child, grandchild],
    response: { code: "unknown", action: "delete", source, target: "" },
  },
])(
  "shows every original item after helper loss, recursive=$recursive",
  async ({ recursive, names, response }) => {
    const { page, confirm } = await preview(recursive, names);
    try {
      await confirm(response);
      const rows = page.findAll("li");
      expect(rows).toHaveLength(names.length);
      rows.forEach((row, i) => {
        expect(row.text()).toContain(names[i]);
        expect(row.text()).toContain(i18n.global.t("sd_unknown"));
      });
      expect(page.text()).toContain(i18n.global.t("reviewRestore"));
      expect(sessionStorage.getItem("zfs.restore.review")).toBe("sealed");
      expect(page.find(".el-button--primary").exists()).toBe(false);
    } finally {
      page.unmount();
    }
  },
);
it("keeps partial outcomes for recursive deletion", async () => {
  const names = [source, child, grandchild];
  const { page, confirm, spec } = await preview(true, names);
  try {
    const states = ["skipped", "unknown", "deleted"];
    await confirm({
      ...spec,
      code: "unknown",
      items: names.map((name, i) => ({ ...impact(name, i), state: states[i] })),
    });
    const rows = page.findAll("li");
    ["rs_skipped", "sd_unknown", "rs_deleted"].forEach((key, i) =>
      expect(rows[i]!.text()).toContain(i18n.global.t(key)),
    );
  } finally {
    page.unmount();
  }
});
it.each([
  [false, [source], {}],
  [false, [source, ...batch, child], {}],
  [false, [source, child, grandchild], {}],
  [false, [source, ...batch], { additional: [child, grandchild] }],
  [true, [source, child], { recursive: false }],
  [true, [source, "tank/data2@old"], {}],
  [true, [source, "tank/data/sub@new"], {}],
  [true, [source, child, child], {}],
  [true, [source, child], { items: [impact(source, 0), impact(child, 0)] }],
  [
    true,
    [source, child],
    { items: [impact(source, 0), { ...impact(child, 1), tx: 11 }] },
  ],
])(
  "rejects mismatched deletion scope %#",
  async (recursive, names, overrides) => {
    const { page } = await preview(recursive, names, overrides);
    try {
      expect(page.find('[role="alert"]').exists()).toBe(true);
      expect(page.find("input").exists()).toBe(false);
      expect(page.text()).not.toContain(i18n.global.t("rs_apply"));
      expect(sessionStorage.getItem("zfs.restore.review")).toBeNull();
    } finally {
      page.unmount();
    }
  },
);
