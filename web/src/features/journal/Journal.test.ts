// @vitest-environment jsdom
import { flushPromises, mount } from "@vue/test-utils";
import { expect, it, vi, afterEach } from "vitest";
import { i18n } from "../../i18n";
import Journal from "./Journal.vue";

const original = i18n.global.locale.value;
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.documentElement.classList.remove("dark");
  i18n.global.locale.value = original;
});
it.each(["zh-CN", "en"] as const)(
  "filters, follows and downloads text until revoked (%s)",
  async (locale) => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    i18n.global.locale.value = locale;
    document.documentElement.classList.toggle("dark", locale === "en");
    const calls: Record<string, unknown>[] = [];
    const message = "<b>password=synthetic\n</b>";
    const confirm = vi.fn(() => false);
    vi.stubGlobal("confirm", confirm);
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, "click")
      .mockImplementation(() => {});
    let saved: Blob | undefined;
    const blob = vi.fn((file: Blob) => {
      saved = file;
      return "blob:test";
    });
    vi.stubGlobal(
      "URL",
      class extends URL {
        static createObjectURL = blob;
        static revokeObjectURL = vi.fn();
      },
    );
    vi.stubGlobal(
      "fetch",
      vi.fn(async (path: string, init: RequestInit) => {
        if (path === "/api/csrf")
          return Response.json({ data: { csrf: "csrf" } });
        const q = JSON.parse(String(init.body));
        calls.push(q);
        return Response.json({
          data: {
            entries: [
              {
                at: "2026-01-01T00:00:00Z",
                level: "6",
                source: "demo.service",
                message,
              },
            ],
            truncated: q.export,
          },
        });
      }),
    );
    const w = mount(Journal, {
      props: { admin: true },
      global: { plugins: [i18n] },
    });
    await flushPromises();
    expect(w.text()).toContain(message);
    expect(w.find("b").exists()).toBe(false);
    await w.find("input").setValue("synthetic");
    const buttons = w.findAll("button");
    await buttons[1]!.trigger("click");
    await flushPromises();
    await vi.advanceTimersByTimeAsync(2000);
    await flushPromises();
    expect(calls).toHaveLength(3);
    expect(calls[1]).toMatchObject({ text: "synthetic" });
    expect(calls[2]).toEqual(calls[1]);
    await buttons[2]!.trigger("click");
    expect(confirm).toHaveBeenCalledWith(i18n.global.t("journalWarning"));
    expect(calls).toHaveLength(3);
    confirm.mockReturnValue(true);
    await buttons[2]!.trigger("click");
    await flushPromises();
    expect(calls[3]).toEqual({ ...calls[1], export: true });
    expect(click).toHaveBeenCalledOnce();
    expect(JSON.parse(await saved!.text()).message).toBe(message);
    expect(w.text()).toContain(i18n.global.t("journalIncomplete"));
    await buttons[1]!.trigger("click");
    await w.setProps({ admin: false });
    await flushPromises();
    await vi.advanceTimersByTimeAsync(4000);
    expect(w.text()).not.toContain(message);
    expect(w.find("form").exists()).toBe(false);
    expect(calls).toHaveLength(4);
    w.unmount();
  },
);

it("distinguishes loading, empty, unavailable, failed and revoked responses", async () => {
  const responses = [
    Response.json({ data: { entries: [], truncated: false } }),
    ...["journal_unavailable", "journal_failed", "unauthorized"].map((code) =>
      Response.json(
        { error: { code } },
        { status: code === "unauthorized" ? 401 : 503 },
      ),
    ),
  ];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) =>
      path === "/api/csrf"
        ? Response.json({ data: { csrf: "test" } })
        : responses.shift(),
    ),
  );
  const w = mount(Journal, {
    props: { admin: true },
    global: { plugins: [i18n] },
  });
  expect(w.text()).toContain(i18n.global.t("journalLoading"));
  await flushPromises();
  expect(w.text()).toContain(i18n.global.t("empty"));
  for (const key of ["journalUnavailable", "journalFailed", "adminOnly"]) {
    await w.get("form").trigger("submit");
    await flushPromises();
    expect(w.get('[role="alert"]').text()).toBe(i18n.global.t(key));
    expect(w.text()).not.toContain(i18n.global.t("empty"));
  }
  w.unmount();
});
