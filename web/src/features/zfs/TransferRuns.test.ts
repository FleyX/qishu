// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { VueQueryPlugin } from "@tanstack/vue-query";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import TransferRuns from "./TransferRuns.vue";

it("loads only on demand and shows the remote source first for pull", async () => {
  const plan = {
    timer: "backup.timer",
    kind: "pull",
    target: "remote/photos",
    rules: [],
    result: "failed",
  };
  const fetch = vi.fn().mockResolvedValueOnce(
    Response.json({
      data: {
        rows: [{ dataset: "tank/archive", plans: [plan] }],
        cloud: [],
        partial: false,
      },
    }),
  );
  vi.stubGlobal("fetch", fetch);
  const page = mount(TransferRuns, {
    global: { plugins: [i18n, VueQueryPlugin], stubs: { RouterLink: true } },
  });
  try {
    expect(fetch).not.toHaveBeenCalled();
    page.get("details").element.open = true;
    await page.get("details").trigger("toggle");
    await flushPromises();
    expect(
      page
        .findAll("td")
        .slice(1, 3)
        .map((c) => c.text()),
    ).toEqual(["remote/photos", "tank/archive"]);
    await page.get("select").setValue("success");
    expect(page.find("tbody").exists()).toBe(false);
    expect(fetch).toHaveBeenCalledTimes(1);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
