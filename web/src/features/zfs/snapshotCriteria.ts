import type { LocationQuery } from "vue-router";
import type { ListCriteria } from "../../components/ResourceList.vue";
export const origins = ["qishu", "external", "unknown"];
export const ranges = [
  ["today", "today"],
  ["7", "week"],
  ["30", "month"],
  ["custom", "custom"],
] as const;
function validDay(value: string) {
  if (!/^\d{4}-\d\d-\d\d$/.test(value)) return false;
  const date = new Date(value);
  return (
    Number.isFinite(date.getTime()) && date.toISOString().startsWith(value)
  );
}

export function readCriteria(query: LocationQuery): ListCriteria {
  const read = (key: string) =>
    typeof query[key] === "string" ? query[key] : "";
  const filters: Record<string, string> = {};
  if (read("dataset")) filters.dataset = read("dataset");
  if (origins.includes(read("origin"))) filters.origin = read("origin");
  if (ranges.some(([value]) => value === read("range")))
    filters.range = read("range");
  if (filters.range === "custom") {
    for (const key of ["from", "to"])
      if (validDay(read(key))) filters[key] = read(key);
  }
  const page = Number(read("page"));
  return {
    filters,
    query: read("q"),
    sort: ["asc", "name", "used"].includes(read("sort")) ? read("sort") : "",
    page: Number.isSafeInteger(page) && page > 0 ? page : 1,
  };
}

export function snapshotQuery(criteria: ListCriteria) {
  const query: Record<string, string> = {};
  if (criteria.query) query.q = criteria.query;
  if (criteria.sort) query.sort = criteria.sort;
  if (criteria.page && criteria.page > 1) query.page = String(criteria.page);
  for (const [key, value] of Object.entries(criteria.filters ?? {}))
    if (value) query[key] = value;
  return query;
}

// 用本地日历日处理夏令时切换，截止日包含全天。
function day(date: Date) {
  return [
    date.getFullYear(),
    String(date.getMonth() + 1).padStart(2, "0"),
    String(date.getDate()).padStart(2, "0"),
  ].join("-");
}
export function inRange(createdAt: number, range: string) {
  const end = new Date();
  const start = new Date(end);
  start.setDate(start.getDate() - (Number(range) || 1) + 1);
  const value = day(new Date(createdAt));
  return value >= day(start) && value <= day(end);
}
export function customRange(
  createdAt: number,
  filters: Record<string, string>,
) {
  if (filters.range !== "custom") return true;
  const value = day(new Date(createdAt));
  return (
    (!filters.from || value >= filters.from) &&
    (!filters.to || value <= filters.to)
  );
}
