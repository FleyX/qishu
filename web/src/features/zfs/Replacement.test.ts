// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Replacement from "./Replacement.vue";

it("requires an explicit action and discards stale or cancelled replacement previews", async () => {
  const pool = {
    name: "tank",
    state: "DEGRADED",
    nodes: [{ position: "data.0.0.0", kind: "disk", state: "OFFLINE" }],
    scan: { revision: "one", kind: "NONE", state: "NONE" },
  };
  const actions: boolean[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path, init) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "token" } });
      if (path === "/api/disks")
        return Response.json({
          data: {
            mode: "native",
            partial: false,
            items: [
              {
                identity: "known",
                state: "online",
                name: "sdc",
                nodes: [{ kind: "disk", mounts: [], targets: [] }],
                fingerprint: "stable",
              },
            ],
          },
        });
      const body = JSON.parse(init.body);
      actions.push(body.change.confirmed);
      return Response.json({
        data: {
          code: "preview",
          position: pool.nodes[0].position,
          member: "42",
          target: "stable",
          ticket: "one",
        },
      });
    }),
  );
  const page = mount(Replacement, {
    props: { pool },
    global: { plugins: [i18n] },
  });
  async function click(key: string) {
    await page
      .findAll("button")
      .find((b) => b.text() === i18n.global.t(key))!
      .trigger("click");
    await flushPromises();
  }
  try {
    await click("replaceDisk");
    await click("cancel");
    expect(actions).toEqual([]);
    for (const action of ["cancel", "refresh"]) {
      await click("replaceDisk");
      const selects = page.findAll("select");
      await selects[0].setValue(pool.nodes[0].position);
      await selects[1].setValue("stable");
      await click("replaceCheck");
      expect(page.text()).toContain("tank/data.0.0.0/42");
      expect(page.get("button").attributes("disabled")).toBeDefined();
      await page.get("input[type=password]").setValue("synthetic");
      if (action === "cancel") await click("cancel");
      else
        await page.setProps({
          pool: { ...pool, scan: { ...pool.scan, revision: "two" } },
        });
      expect(page.find("input").exists()).toBe(false);
    }
    expect(actions).toEqual([false, false]);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
