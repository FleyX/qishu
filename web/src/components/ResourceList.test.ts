// @vitest-environment jsdom
import { mount } from "@vue/test-utils";
import { expect, it } from "vitest";
import { i18n } from "../i18n";
import ResourceList from "./ResourceList.vue";

function renderList() {
  return mount(ResourceList<string>, {
    global: { plugins: [i18n] },
    props: {
      rows: ["tank/c", "tank/a", "tank/b", "pool/b"],
      searchText: (name: string) => name,
      filters: [
        {
          key: "pool",
          label: "存储池",
          options: [{ value: "tank", label: "tank" }],
          matches: (name: string, value: string) =>
            name.startsWith(value + "/"),
        },
      ],
      sorts: [
        {
          key: "name",
          label: "名称",
          compare: (a: string, b: string) => a.localeCompare(b),
        },
      ],
      pageSize: 2,
    },
    slots: { default: '<output>{{params.rows.join(",")}}</output>' },
  });
}
it("combines local filters before sorting and paging, then resets to source order", async () => {
  const list = renderList();
  const [pool, sort, page] = list.findAll("select");
  await page.setValue("2");
  expect(list.get("output").text()).toBe("tank/b,pool/b");
  await pool.setValue("tank");
  await sort.setValue("name");
  expect(list.get("output").text()).toBe("tank/a,tank/b");
  expect(list.text()).toContain("3 / 4");
  await list.findAll("button").at(-1)!.trigger("click");
  expect(list.get("output").text()).toBe("tank/c");
  await list.get("input").setValue(" B ");
  expect(list.get("output").text()).toBe("tank/b");
  await list.get("input").setValue("pool");
  expect(list.text()).toContain("没有匹配项");
  expect(list.text()).toContain("0 / 4");
  await list.get("button").trigger("click");
  expect(list.get("output").text()).toBe("tank/c,tank/a");
  expect(list.emitted("update:criteria")?.at(-1)).toEqual([{}]);
});
it("restores page and filters and clamps the visible range after refresh", async () => {
  const list = renderList();
  await list.setProps({ criteria: { query: "tank", page: 2 } });
  expect(list.get("output").text()).toBe("tank/b");
  await list.setProps({ rows: ["tank/a", "pool/b"] });
  expect(list.get("output").text()).toBe("tank/a");
});
it("distinguishes empty, partial, loading and denied data without exposing stale rows", async () => {
  const list = renderList();
  await list.setProps({ pending: true });
  expect(list.get("[role=status]").text()).toContain("加载");
  expect(list.find("output").exists()).toBe(false);
  await list.setProps({ pending: false, partial: "来源超时，请刷新" });
  expect(list.get("[role=alert]").text()).toContain("来源超时，请刷新");
  expect(list.get("output").text()).toContain("tank");
  await list.setProps({ error: "无权限，请联系管理员" });
  expect(list.text()).toBe("无权限，请联系管理员");
  await list.setProps({ error: "", rows: [] });
  expect(list.text()).toContain("仅有部分数据");
  expect(list.text()).not.toContain("暂无记录");
  await list.setProps({ partial: "" });
  expect(list.text()).toContain("暂无记录");
});
it("applies custom conditions and discards them when reset", async () => {
  const list = renderList();
  await list.setProps({
    criteria: { filters: { from: "b" } },
    matches: (name: string, values: Record<string, string>) =>
      !values.from || name.slice(-1) >= values.from,
  });
  expect(list.get("output").text()).toBe("tank/c,tank/b");
  await list.get("button").trigger("click");
  expect(list.get("output").text()).toBe("tank/c,tank/a");
});

it("locates a late result beyond page one only after the list grants access", async () => {
  const rows = Array.from({ length: 24 }, (_, i) => "volume-" + i);
  const list = mount(ResourceList<string>, {
    global: { plugins: [i18n], provide: { searchTarget: () => "volume-20" } },
    props: {
      rows,
      error: "denied",
      searchText: (name) => name,
      searchTarget: (name) => name,
    },
    slots: { default: '<output>{{params.rows.join(",")}}</output>' },
  });
  expect(list.emitted("update:criteria")).toBeUndefined();
  expect(list.text()).not.toContain("volume-20");
  await list.setProps({ error: "", pending: true });
  expect(list.emitted("update:criteria")).toBeUndefined();
  await list.setProps({ pending: false });
  expect(list.get("output").text()).toContain("volume-20");
  expect(list.emitted("update:criteria")).toEqual([[{ page: 2 }]]);
});

it("reveals an authorized global hit hidden by local criteria and keeps sorting", async () => {
  const list = mount(ResourceList<string>, {
    global: { plugins: [i18n], provide: { searchTarget: () => "a" } },
    props: {
      rows: ["b", "c"],
      criteria: { query: "b", filters: { prefix: "b" }, sort: "descending" },
      matches: (name, filters) =>
        !filters.prefix || name.startsWith(filters.prefix),
      sorts: [
        {
          key: "descending",
          label: "descending",
          compare: (a, b) => b.localeCompare(a),
        },
      ],
      pageSize: 2,
      searchText: (name) => name,
      searchTarget: (name) => name,
    },
    slots: { default: '<output>{{params.rows.join(",")}}</output>' },
  });
  expect(list.emitted("update:criteria")).toBeUndefined();
  await list.setProps({ rows: ["a", "b", "c"] });
  expect(list.get("output").text()).toBe("a");
  expect(list.emitted("update:criteria")?.at(-1)).toEqual([
    { sort: "descending", page: 2 },
  ]);
});
