import { afterEach, expect, it, vi } from "vitest";
import { match, sources, pages } from "./catalog";

afterEach(() => vi.unstubAllGlobals());
it("ranks exact, prefix, substring and ordered bilingual matches", () => {
  expect(match("磁盘", ["磁盘"])).toBe(4);
  expect(match("disk", ["Disks"])).toBe(3);
  expect(match("isk", ["Disks"])).toBe(2);
  expect(match("dks", ["Disks"])).toBe(1);
  expect(match("存池", ["存储池"])).toBe(1);
  expect(match("盘磁", ["磁盘"])).toBe(0);
});
it.each([true, false])(
  "projects only permitted names and issues only list actions, admin=%s",
  async (admin) => {
    const data: Record<string, unknown> = {
      csrf: { csrf: "test" },
      disks: { items: [{ name: "sda" }] },
      tasks: {
        items: Array.from({ length: 51 }, (_, i) => ({
          name: i + ".timer",
          script: "secret",
        })),
      },
      "zfs/pools": { available: true, items: [{ name: "pool" }] },
      "zfs/datasets": {
        available: true,
        items: [{ name: "pool/docs" }],
        skipped: ["sleeping"],
      },
      "zfs/snapshots": {
        available: true,
        items: [{ name: "pool/docs@daily" }],
        failed: ["broken"],
      },
      navigation: {
        links: [{ id: 42, link: { name: "portal", lan: "secret" } }],
      },
      identities: {
        code: "ok",
        users: [{ name: "linux" }],
        groups: [{ name: "media" }],
      },
      services: { code: "partial", units: [{ name: "cache.service" }] },
      accounts: [{ username: "owner" }],
      settings: { policy: {}, access: {} },
      shares: {
        code: "ok",
        smb: { state: "managed" },
        nfs: { state: "managed" },
        shares: [{ name: "files" }],
        exports: [{ path: "/srv/docs" }],
      },
    };
    const calls: string[] = [];
    vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
      const key = url.slice(5);
      calls.push(key);
      if (init?.method)
        expect(JSON.parse(String(init.body))).toEqual({ action: "list" });
      expect(data[key]).toBeDefined();
      return Response.json({ data: data[key] });
    });
    const loaded = await Promise.all(
      sources(admin, new AbortController().signal).map((s) => s.load()),
    );
    const hits = loaded.flatMap((r) => r.hits);
    expect(loaded.filter((x) => x.partial)).toHaveLength(3);
    expect(hits.map((x) => x.name)).toEqual(
      expect.arrayContaining([
        "sda",
        "pool",
        "pool/docs",
        "pool/docs@daily",
        "linux",
        "media",
        "cache.service",
        "portal",
      ]),
    );
    expect(hits.find((x) => x.name === "50.timer")?.page).toBe(2);
    expect(JSON.stringify(hits)).not.toContain("secret");
    for (const key of ["accounts", "settings", "shares"])
      expect(calls.includes(key)).toBe(admin);
    if (admin) {
      expect(hits.map((x) => x.name)).toEqual(
        expect.arrayContaining(["owner", "files", "/srv/docs"]),
      );
      expect(hits.some((x) => x.key === "trustedNetworks")).toBe(true);
    } else expect(pages(false).map((x) => x.path)).not.toContain("/settings");
  },
);

it("reserves snapshot policies and background operations for admins", () => {
  expect(pages(true).map((hit) => hit.path)).not.toContain("/zfs/schedules");
  for (const path of ["/operations", "/files", "/shares"]) {
    expect(pages(false).map((hit) => hit.path)).not.toContain(path);
    expect(pages(true).map((hit) => hit.path)).toContain(path);
  }
});
