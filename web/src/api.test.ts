import { afterEach, expect, it, vi } from "vitest";
import { request } from "./api";
afterEach(() => {
  vi.unstubAllGlobals();
});
it("unwraps data", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue(Response.json({ data: 42 })),
  );
  expect(await request("test")).toBe(42);
});
it("preserves error codes", async () => {
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockResolvedValue(
        Response.json({ error: { code: "not_found" } }, { status: 404 }),
      ),
  );
  await expect(request("test")).rejects.toMatchObject({
    status: 404,
    code: "not_found",
  });
});
