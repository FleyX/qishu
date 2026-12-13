// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Scrub from "./Scrub.vue";

it("binds previews to the scan, cancels without a write and hides controls after demotion", async () => {
  const calls: string[] = [];
  const scan = { kind: "SCRUB", state: "FINISHED", revision: "one", errors: 0 };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path, init) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "token" } });
      const body = JSON.parse(init.body);
      expect(body.allowWake).toBe(true);
      calls.push(body.action);
      if (body.action === "startScrub") {
        expect(body.draft.revision).toBe("bound");
        return Response.json(
          { error: { code: "editor_conflict" } },
          { status: 409 },
        );
      }
      return Response.json({
        data: {
          draft: { revision: "bound", calendar: body.draft.calendar },
          scrub: { external: body.action === "inspectScrub" },
          times: [],
        },
      });
    }),
  );
  const w = mount(Scrub, {
    props: { scan, pool: "tank", admin: true },
    global: { plugins: [i18n] },
  });
  async function click(key: string) {
    const button = w
      .findAll("button")
      .find((b) => b.text() === i18n.global.t(key));
    expect(button).toBeDefined();
    await button!.trigger("click");
    await flushPromises();
  }
  try {
    for (const key of ["scrubStart", "scrubSchedule", "scrubHistory"]) {
      await click(key);
      expect(w.text()).toContain(i18n.global.t("scrubWake"));
      await click("cancel");
      expect(fetch).not.toHaveBeenCalled();
    }
    await click("scrubStart");
    await click("scrubAllow");
    await click("cancel");
    expect(calls).toEqual(["previewScrub"]);
    await click("scrubSchedule");
    await click("scrubAllow");
    expect(w.find("input[type=password]").exists()).toBe(true);
    await w.setProps({ scan: { ...scan, revision: "two" } });
    expect(w.find("input[type=password]").exists()).toBe(false);
    await click("scrubStart");
    await click("scrubAllow");
    await click("confirm");
    expect(w.text()).toContain(i18n.global.t("scrubConflict"));
    await click("scrubHistory");
    await click("scrubAllow");
    expect(w.text()).toContain(i18n.global.t("scrubExternal"));
    await w.setProps({ admin: false });
    expect(w.findAll("button")).toHaveLength(0);
    expect(w.text()).not.toContain(i18n.global.t("scrubExternal"));
  } finally {
    w.unmount();
    vi.unstubAllGlobals();
  }
});
