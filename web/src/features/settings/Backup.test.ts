// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import Backup from "./Backup.vue";

it("keeps file checks separate from recovery and clears revoked copies", async () => {
  const file = "panel-1800000000000-core-" + "a".repeat(64) + ".age";
  const data = { files: [file], recipient: "age1test" };
  const ok = (value: unknown) => Response.json({ data: value });
  const responses = [
    ok(data),
    ok({ ...data, checked: true }),
    ok({ ...data, checked: false }),
    Response.json({ error: { code: "forbidden" } }, { status: 403 }),
  ];
  const fetch = vi.fn(async (path: string) =>
    path === "/api/csrf" ? ok({ csrf: "token" }) : responses.shift(),
  );
  vi.stubGlobal("fetch", fetch);
  const page = mount(Backup, { global: { plugins: [i18n] } });
  try {
    const click = async (selector: string) => {
      await page.get(selector).trigger("click");
      await flushPromises();
    };
    await click("button");
    await click(".copy button");
    expect(page.get("[role=status]").text()).toContain("未验证实际恢复");
    await click(".copy button");
    expect(page.get("[role=alert]").text()).toContain("文件检查失败");
    expect(page.find("[role=status]").exists()).toBe(false);
    await click(".copy button");
    expect(page.find(".copy").exists()).toBe(false);
    expect(page.text()).not.toContain("age1test");
    expect(page.get("[role=alert]").text()).toContain("拒绝");
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});

it("accepts complete binary downloads and rejects truncated or damaged copies", async () => {
  const { download } = await import("../../api");
  const binary = (size: number) =>
    new Response("age", {
      headers: {
        "Content-Type": "application/octet-stream",
        "Content-Length": String(size),
      },
    });
  const responses = [
    binary(3),
    binary(4),
    Response.json({ data: { checked: false } }),
  ];
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => responses.shift()),
  );
  try {
    expect((await download("backups", {})).size).toBe(3);
    await expect(download("backups", {})).rejects.toThrow("invalid_response");
    await expect(download("backups", {})).rejects.toThrow("backup_bad");
  } finally {
    vi.unstubAllGlobals();
  }
});
