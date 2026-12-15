// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { ElSelect } from "element-plus";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import CreatePool from "./CreatePool.vue";

it.each([0, 401, 403])(
  "reports unknown without retry after confirmation fails with %i",
  async (status) => {
    const target = "a".repeat(64);
    const data = (data: object) => Response.json({ data });
    const csrf = () => data({ csrf: "test" });
    const fetch = vi
      .fn()
      .mockResolvedValueOnce(csrf())
      .mockResolvedValueOnce(
        data({ code: "preview", ticket: "test", capacity: 1024, tolerance: 0 }),
      )
      .mockResolvedValueOnce(csrf())
      .mockImplementationOnce(async () => {
        if (!status) throw new Error();
        return Response.json({ error: { code: "forbidden" } }, { status });
      });
    vi.stubGlobal("fetch", fetch);
    const page = mount(CreatePool, {
      props: {
        items: [
          {
            name: "sda",
            state: "online",
            identity: "known",
            fingerprint: target,
            nodes: [{ name: "sda", kind: "disk", targets: [], mounts: [] }],
          },
        ],
        capacity: String,
      },
      global: { plugins: [i18n] },
    });
    try {
      expect(fetch).not.toHaveBeenCalled();
      await page.find("input").setValue("tank");
      page
        .findAllComponents(ElSelect)[2]
        .vm.$emit("update:modelValue", [target]);
      await flushPromises();
      await page.findAll("button").at(-1)!.trigger("click");
      await flushPromises();
      expect(page.get(".danger").text()).toContain("无冗余");
      expect(page.text()).toContain(target);
      const [name, password] = page.findAll("input");
      await password.setValue("synthetic");
      const submit = page.findAll("button").at(-1)!;
      expect(submit.element.disabled).toBe(true);
      await name.setValue("tank");
      await submit.trigger("click");
      await flushPromises();
      expect(fetch).toHaveBeenCalledTimes(4);
      expect(page.emitted("refresh")).toBeUndefined();
      expect(JSON.parse(fetch.mock.calls[3][1].body).change).toEqual({
        name: "tank",
        compatibility: "off",
        groups: [{ kind: "single", members: [{ name: "sda", target }] }],
        allowWake: true,
        confirmed: true,
        ticket: "test",
      });
      expect(page.get("[role=alert]").text()).toContain("结果未知");
      expect(page.find("[type=password]").exists()).toBe(false);
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
    }
  },
);
