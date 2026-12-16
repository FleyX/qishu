// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { ElSelect } from "element-plus";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import ExpandPool from "./ExpandPool.vue";

it.each(["add", "convert", "extend", "replace", "widen"])(
  "checks %s after lost response without replay",
  async (mode) => {
    const target = "a".repeat(64);
    const data = (data: object) => Response.json({ data });
    const state = {
      poolID: "12",
      size: 200,
      layout: [
        {
          leaves: mode === "widen" || mode === "extend" ? ["21", "22"] : ["21"],
          kind:
            mode === "widen"
              ? "raidz1"
              : mode === "extend"
                ? "mirror"
                : "single",
          id: "20",
          members:
            mode === "widen" || mode === "extend" ? ["old", "peer"] : ["old"],
        },
      ],
    };
    const calls: Record<string, unknown>[] = [];
    const fetch = vi.fn(async (path: string, init: RequestInit) => {
      if (path === "/api/csrf") return data({ csrf: "test" });
      const q = JSON.parse(String(init.body));
      calls.push(q);
      if (q.change.confirmed) throw new Error();
      if (q.change.mode === "inspect")
        return data({
          ...state,
          code: "inspected",
          check: calls.length > 1 ? "proof" : undefined,
        });
      if (q.change.mode === "check") return data({ ...state, code: "running" });
      return data({
        ...state,
        code: "preview",
        ticket: "once",
        capacity: mode === "add" ? 100 : undefined,
        check: "proof",
        tolerance: 1,
      });
    });
    vi.stubGlobal("fetch", fetch);
    function open() {
      return mount(ExpandPool, {
        props: {
          items: [
            {
              name: "sda",
              identity: "known",
              state: "online",
              fingerprint: target,
              nodes: [{ name: "sda", kind: "disk", mounts: [], targets: [] }],
            },
          ],
          capacity: (n) => (n === undefined ? "未知" : String(n)),
        },
        global: { plugins: [i18n] },
      });
    }
    let page = open();
    async function click(i = 0) {
      await page.findAll("button.el-button")[i].trigger("click");
      await flushPromises();
    }
    try {
      await page.get("input").setValue("tank");
      await click();
      const selects = page.findAllComponents(ElSelect);
      if (mode !== "add")
        selects[0].vm.$emit(
          "update:modelValue",
          mode === "replace" ? "replace-21" : "20",
        );
      selects[1].vm.$emit("update:modelValue", [target]);
      await flushPromises();
      await click();
      expect(calls[1].change).toMatchObject({
        mode,
        poolID: "12",
        allowWake: true,
      });
      if (mode === "replace" || mode === "widen") {
        expect(calls[1].change).toMatchObject({
          vdev: mode === "replace" ? "21" : "20",
          groups: [{ kind: "single", members: [{ target, name: "sda" }] }],
        });
        expect(page.text()).toContain("冗余不变");
        expect(page.text()).not.toContain("预计新增可用容量");
      }
      if (mode === "extend" || mode === "convert")
        expect(page.text()).toContain("预计新增可用容量 未知");
      expect(page.get('[aria-current="step"]').text()).toContain("复核并确认");
      expect(page.text()).toContain(target);
      const [name, password] = page.findAll("input");
      await password.setValue("synthetic");
      expect(page.get("button").element.disabled).toBe(true);
      await name.setValue("tank");
      await click();
      expect(page.get("[role=alert]").text()).toContain("结果未知");
      expect(page.emitted("refresh")).toBeUndefined();
      expect(calls).toHaveLength(3);
      expect(calls[2].change).toMatchObject({
        mode,
        confirmed: true,
        check: "proof",
        ticket: "once",
      });
      page.unmount();
      page = open();
      await page.get("input").setValue("tank");
      await click();
      await click();
      expect(calls[4]).toEqual({
        change: {
          name: "tank",
          groups: [],
          mode: "check",
          poolID: "12",
          allowWake: true,
          check: "proof",
        },
        password: "",
        confirmName: "",
      });
      expect(page.get("[role=alert]").text()).toContain("正在重建");
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
    }
  },
);
