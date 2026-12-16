import { it, expect, vi } from "vitest";
import { readCriteria, snapshotQuery, inRange } from "./snapshotCriteria";

it("restores only supported snapshot filters, ordering and page", () => {
  const query = {
    dataset: "tank/a",
    range: "custom",
    from: "2024-02-29",
    to: "2024-03-01",
    q: "daily",
    origin: "unknown",
    sort: "asc",
    page: "12",
  };
  expect(snapshotQuery(readCriteria(query))).toEqual(query);
  expect(
    snapshotQuery(
      readCriteria({
        ...query,
        origin: "forged",
        from: "2025-02-29",
        sort: "invalid",
        page: "-1",
        ticket: "private",
        q: ["x", "y"],
      }),
    ),
  ).toEqual({ dataset: "tank/a", range: "custom", to: "2024-03-01" });
});
it("counts local calendar days through today, excluding tomorrow", () => {
  vi.useFakeTimers();
  try {
    vi.setSystemTime(new Date(2026, 11, 16, 8));
    for (const days of [1, 7, 30]) {
      const range = days === 1 ? "today" : String(days);
      expect(inRange(new Date(2026, 11, 17 - days).getTime(), range)).toBe(
        true,
      );
      expect(inRange(new Date(2026, 11, 17 - days).getTime() - 1, range)).toBe(
        false,
      );
      expect(inRange(new Date(2026, 11, 17).getTime(), range)).toBe(false);
    }
  } finally {
    vi.useRealTimers();
  }
});
