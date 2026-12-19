// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import VolumeDialog from "./VolumeDialog.vue";

it("previews without writing, discards stale confirmation and preserves the draft", async () => {
  const requests: unknown[] = [];
  const ticket = "a".repeat(64);
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, init: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "test" } });
      requests.push(JSON.parse(String(init.body)));
      return requests.length === 1
        ? Response.json({
            data: {
              code: "ok",
              current: "0",
              target: "8388608",
              available: "16777216",
              ticket,
            },
          })
        : Response.json({ error: { code: "zvol_identity" } }, { status: 409 });
    }),
  );
  const page = mount(VolumeDialog, {
    props: { name: "", grow: false, parents: ["tank"] },
    global: {
      plugins: [i18n],
      stubs: {
        ElDialog: { template: '<div><slot/><slot name="footer"/></div>' },
      },
    },
  });
  try {
    const fields = page.findAll("input");
    await page.get("select").setValue("tank");
    await fields[0].setValue("test");
    await fields[1].setValue("8");
    await page.get(".el-button--primary").trigger("click");
    await flushPromises();
    const q = { name: "tank/test", action: "create", mib: 8 };
    expect(requests).toEqual([q]);
    expect(page.text()).toContain("8388608");
    await page.get(".el-button--primary").trigger("click");
    await flushPromises();
    expect(requests).toEqual([q, { ...q, ticket, confirmed: true }]);
    expect(page.text()).toContain(i18n.global.t("zvol_identity"));
    expect(page.findAll("input").map((f) => f.element.value)).toEqual([
      "test",
      "8",
    ]);
    await page.get("button").trigger("click");
    expect(page.emitted("close")).toHaveLength(1);
    expect(requests).toHaveLength(2);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
