// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Encryption from "./Encryption.vue";

it.each([
  [0, "offline", "key_unknown"],
  [401, "unauthorized", "key_unknown"],
  [403, "forbidden", "key_unknown"],
  [408, "timeout", "key_unknown"],
  [401, "invalid_credentials", "invalid_credentials"],
] as const)(
  "discards secrets after confirmation returns %i %s",
  async (status, code, notice) => {
    const response = (data: object) => Response.json({ data });
    const fetch = vi
      .fn()
      .mockResolvedValueOnce(response({ csrf: "test" }))
      .mockResolvedValueOnce(
        response({
          code: "preview",
          ticket: "one",
          poolId: "1",
          state: "absent",
        }),
      )
      .mockResolvedValueOnce(response({ csrf: "test" }))
      .mockImplementationOnce(async () => {
        if (!status) throw new Error();
        return Response.json({ error: { code } }, { status });
      });
    vi.stubGlobal("fetch", fetch);
    const page = mount(Encryption, { global: { plugins: [i18n] } });
    try {
      expect(fetch).not.toHaveBeenCalled();
      await page.get("summary").trigger("click");
      await page.get("input").setValue("tank/vault");
      await page.findAll("button")[1].trigger("click");
      await flushPromises();
      expect(JSON.parse(fetch.mock.calls[1][1].body)).toEqual({
        change: { mode: "create", name: "tank/vault", allowWake: true },
      });
      const fields = page.findAll("input");
      expect(fields.slice(2).map((x) => x.attributes("type"))).toEqual([
        "password",
        "password",
        "password",
      ]);
      for (const [i, v] of [
        "tank/vault",
        "admin-test",
        "key-test",
        "different",
      ].entries())
        await fields[i + 1].setValue(v);
      expect(page.findAll("button")[1].element.disabled).toBe(true);
      await fields[4].setValue("key-test");
      await page.findAll("button")[1].trigger("click");
      await flushPromises();
      expect(fetch).toHaveBeenCalledTimes(4);
      expect(page.text()).toContain(i18n.global.t(notice));
      expect(page.html()).not.toContain("key-test");
      expect(page.findAll('input[type="password"]')).toHaveLength(0);
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
    }
  },
);

it("reads status on demand in both locales and themes and handles revoked access", async () => {
  const locale = i18n.global.locale.value;
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
    .mockResolvedValueOnce(
      Response.json({
        data: {
          code: "checked",
          poolId: "1",
          id: "2",
          state: "unavailable",
          root: "tank/key",
        },
      }),
    )
    .mockResolvedValueOnce(
      Response.json({ error: { code: "forbidden" } }, { status: 403 }),
    );
  vi.stubGlobal("fetch", fetch);
  const page = mount(Encryption, { global: { plugins: [i18n] } });
  try {
    expect(page.get("button").element.disabled).toBe(true);
    await page.get("input").setValue("tank/key");
    await page.get("button").trigger("click");
    await flushPromises();
    for (const dark of [true, false])
      for (const lang of ["zh-CN", "en"] as const) {
        document.documentElement.classList.toggle("dark", dark);
        i18n.global.locale.value = lang;
        await flushPromises();
        expect(page.text()).toContain(
          lang === "zh-CN" ? "密钥未加载" : "Key unloaded",
        );
      }
    await page.get("button").trigger("click");
    await flushPromises();
    expect(page.text()).toContain(i18n.global.t("forbidden"));
    expect(page.text()).not.toContain("Key unloaded");
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
    i18n.global.locale.value = locale;
    document.documentElement.classList.remove("dark");
  }
});
