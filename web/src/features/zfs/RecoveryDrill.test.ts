// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import RecoveryDrill from "./RecoveryDrill.vue";

it("requires explicit wake and distinguishes inspection, cancellation and submission", async () => {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const page = mount(RecoveryDrill, { global: { plugins: [i18n] } });
  const body = () => JSON.parse(fetch.mock.calls.at(-1)![1].body);
  const click = async (index: number, data: object, status = 200) => {
    fetch
      .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
      .mockResolvedValueOnce(
        Response.json(
          status === 200 ? { data } : { error: { code: "editor_conflict" } },
          { status },
        ),
      );
    await page.findAll("button")[index]!.trigger("click");
    expect(page.get("[role=status]").text()).toBe(i18n.global.t("drillBusy"));
    await flushPromises();
  };
  try {
    page.get("details").element.setAttribute("open", "");
    await page.get("input").setValue("vault/data@s");
    expect(fetch).not.toHaveBeenCalled();
    const plan = {
      draft: { revision: "ticket" },
      replication: [{ guid: "123" }],
    };
    await click(1, plan);
    expect(body()).toMatchObject({
      action: "previewDrill",
      allowWake: true,
      replication: {
        source: "vault/data",
        target: "vault/data@s",
        direction: "drill",
      },
    });
    await click(0, {});
    expect(body()).toEqual({
      action: "cancelDrill",
      confirmed: false,
      draft: {},
    });
    await click(1, plan);
    fetch.mockResolvedValueOnce(Response.json({ data: {} }));
    window.dispatchEvent(new Event("pagehide"));
    await flushPromises();
    expect(body()).toEqual({
      action: "cancelDrill",
      draft: {},
      confirmed: false,
    });
    expect(fetch.mock.calls.at(-1)![1].keepalive).toBe(true);
    await click(0, { draft: {} });
    expect(page.text()).toContain(i18n.global.t("drillEmpty"));
    await page.get("button").trigger("click");
    await click(0, {
      draft: {},
      drill: {
        guid: "123",
        at: 1,
        status: "failed",
        integrity: "none",
        samples: 0,
        current: false,
        leftover: "vault/temp",
      },
    });
    expect(page.text()).toContain(i18n.global.t("sample_none"));
    expect(page.text()).toContain(i18n.global.t("drillPast"));
    expect(page.text()).toContain("vault/temp");
    expect(page.findAll("button")).toHaveLength(1);
    await page.get("button").trigger("click");
    await click(1, {}, 409);
    expect(page.text()).toContain(i18n.global.t("drillConflict"));
    await click(1, plan);
    await click(1, {});
    expect(body()).toMatchObject({
      action: "runDrill",
      confirmed: true,
      draft: { revision: "ticket" },
    });
    expect(page.text()).toContain(i18n.global.t("repQueued"));
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
