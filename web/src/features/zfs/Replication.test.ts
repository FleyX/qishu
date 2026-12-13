// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Replication from "./Replication.vue";

it("requires explicit wake, clears confirmation on cancel and denies readers", async () => {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const locale = i18n.global.locale.value;
  const page = mount(Replication, {
    props: { admin: true },
    global: { plugins: [i18n] },
  });
  const reply = (data: object) =>
    fetch
      .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
      .mockResolvedValueOnce(Response.json({ data }));
  const plan = {
    draft: { revision: "ticket" },
    replication: [
      {
        source: "a/data",
        target: "b/copy",
        point: "s",
        baseline: "old",
        mode: "resume",
        guid: "123",
      },
    ],
  };
  const click = async (index: number) => {
    await page.findAll("button")[index]!.trigger("click");
    await flushPromises();
  };
  const body = () => JSON.parse(fetch.mock.calls.at(-1)![1].body);
  try {
    await page.findAll("input")[0]!.setValue("a/data");
    await page.findAll("input")[1]!.setValue("b/copy");
    expect(fetch).not.toHaveBeenCalled();
    reply(plan);
    await click(1);
    expect(body()).toMatchObject({
      action: "previewReplication",
      confirmed: false,
      allowWake: true,
    });
    expect(page.text()).toContain("123");
    await click(0);
    expect(fetch).toHaveBeenCalledTimes(2);
    i18n.global.locale.value = "en";
    reply(plan);
    await click(1);
    expect(page.text()).toContain("Resume");
    reply({ code: "ok" });
    await click(1);
    expect(body()).toMatchObject({
      action: "runReplication",
      draft: { revision: "ticket" },
      confirmed: true,
    });
    expect(page.text()).toContain("Submitted");
    await page.setProps({ admin: false });
    expect(page.find("button").exists()).toBe(false);
  } finally {
    page.unmount();
    i18n.global.locale.value = locale;
    vi.unstubAllGlobals();
  }
});

it("separates pending, empty and conflicting inventories", async () => {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const page = mount(Replication, {
    props: { admin: true },
    global: { plugins: [i18n] },
  });
  try {
    fetch
      .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
      .mockResolvedValueOnce(
        Response.json({
          data: {
            code: "ok",
            replicaBlocked: true,
            replicaFailure: 1800000000000,
          },
        }),
      );
    await page.get("button").trigger("click");
    await flushPromises();
    expect(page.text()).toContain(
      i18n.global.t("repFailed", {
        at: new Date(1800000000000).toLocaleString(),
      }),
    );
    expect(page.get("[role=status]").text()).toBe(i18n.global.t("repConflict"));
    expect(page.find("table").exists()).toBe(false);
    for (const conflict of [false, true]) {
      let complete!: (r: Response) => void;
      fetch
        .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
        .mockReturnValueOnce(
          new Promise<Response>((resolve) => {
            complete = resolve;
          }),
        );
      await page.get("button").trigger("click");
      await flushPromises();
      expect(page.get("[role=status]").text()).toBe(i18n.global.t("repBusy"));
      complete(
        conflict
          ? Response.json(
              { error: { code: "editor_conflict" } },
              { status: 409 },
            )
          : Response.json({ data: { code: "ok" } }),
      );
      await flushPromises();
      expect(page.get("[role=status]").text()).toBe(
        i18n.global.t(conflict ? "repConflict" : "repEmpty"),
      );
      expect(page.find("table").exists()).toBe(false);
    }
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
