import { request } from "../../api";
import type { paths } from "../../openapi";
import { write } from "../auth/session";

type Data<T> = T extends {
  responses: { 200: { content: { "application/json": { data: infer D } } } };
}
  ? D
  : never;
export type User = Data<paths["/api/session"]["get"]>;
const routes: Record<string, string> = {
  home: "/",
  navigation: "/navigation",
  services: "/services",
  processes: "/processes",
  disks: "/disks",
  pools: "/zfs/pools",
  datasets: "/zfs/datasets",
  protection: "/protection",
  snapshots: "/zfs/snapshots",
  schedules: "/zfs/schedules",
  linuxUsers: "/linux/users",
  linuxGroups: "/linux/groups",
  tasks: "/tasks",
  networkStatus: "/network",
  notifications: "/notifications",
  change: "/password",
};
export type Hit = {
  category: string;
  path: string;
  name?: string;
  key?: string;
  target?: string;
  page?: number;
};
export function pages(admin: string[]): Hit[] {
  return [
    ...Object.entries(routes).map(([category, path]) => ({ category, path })),
    ...admin.map((category) => ({
      category,
      path: category === "fileManager" ? "/files" : "/" + category,
    })),
  ];
}
export function match(query: string, terms: string[]) {
  const needle = query.trim().toLowerCase();
  if (!needle) return 1;
  let best = 0;
  for (const term of terms) {
    const value = term.toLowerCase();
    if (value === needle) return 4;
    if (value.includes(needle))
      best = Math.max(best, value.startsWith(needle) ? 3 : 2);
    else if (!best) {
      let pos = 0;
      for (const c of value)
        if (c === needle[pos] && ++pos === needle.length) {
          best = 1;
          break;
        }
    }
  }
  return best;
}
type Source = {
  category: string;
  load: () => Promise<{ hits: Hit[]; partial?: boolean }>;
};
export function sources(admin: boolean, signal: AbortSignal): Source[] {
  function get<
    K extends
      | "disks"
      | "zfs/pools"
      | "zfs/datasets"
      | "zfs/snapshots"
      | "navigation"
      | "tasks"
      | "accounts"
      | "settings",
  >(path: K) {
    return request<Data<paths[`/api/${K}`]["get"]>>(path, { signal });
  }
  async function list<K extends "shares" | "identities" | "services">(path: K) {
    return request<Data<paths[`/api/${K}`]["post"]>>(path, {
      ...(await write({ action: "list" })),
      signal,
    });
  }
  function hit(category: string, name: string, target = name): Hit {
    if (typeof name !== "string" || !name.trim()) throw new Error();
    return { category, path: routes[category] ?? "/" + category, name, target };
  }
  const result: Source[] = [];
  for (const path of [
    "disks",
    "tasks",
    "zfs/pools",
    "zfs/datasets",
    "zfs/snapshots",
  ] as const) {
    const category = path.replace("zfs/", "");
    result.push({
      category,
      async load() {
        const data = await get(path);
        if (path.startsWith("zfs/") && !("available" in data && data.available))
          throw new Error();
        const partial =
          ("partial" in data && data.partial) ||
          ("skipped" in data && data.skipped.length > 0) ||
          ("failed" in data && data.failed.length > 0);
        return {
          partial,
          hits: data.items.map((item, i) => ({
            ...hit(category, item.name),
            page:
              path === "disks" || path === "tasks"
                ? Math.floor(i / 50) + 1
                : undefined,
          })),
        };
      },
    });
  }
  result.push(
    {
      category: "navigation",
      async load() {
        const data = await get("navigation");
        return {
          hits: data.links.map((x) =>
            hit("navigation", x.link.name, String(x.id)),
          ),
        };
      },
    },
    {
      category: "services",
      async load() {
        const data = await list("services");
        if (!["ok", "partial"].includes(data.code)) throw new Error();
        return {
          partial: data.code === "partial",
          hits: (data.units ?? []).map((u) => hit("services", u.name)),
        };
      },
    },
    {
      category: "linuxSection",
      async load() {
        const data = await list("identities");
        if (data.code !== "ok" || !data.users || !data.groups)
          throw new Error();
        return {
          hits: [
            ...data.users.map((u) => hit("linuxUsers", u.name)),
            ...data.groups.map((g) => hit("linuxGroups", g.name)),
          ],
        };
      },
    },
  );
  if (admin)
    result.push(
      {
        category: "accounts",
        async load() {
          return {
            hits: (await get("accounts")).map((a) =>
              hit("accounts", a.username),
            ),
          };
        },
      },
      {
        category: "settings",
        async load() {
          const data = await get("settings");
          const keys = [
            "failureLimit",
            "idleSeconds",
            "lifetimeSeconds",
            "historyLimit",
            ...(data.access
              ? ["listen", "trustedNetworks", "trustedProxies"]
              : []),
          ];
          if (!data.policy) throw new Error();
          return {
            hits: keys.map((key) => ({
              category: "settings",
              key,
              path: "/settings",
              target: key,
            })),
          };
        },
      },
      {
        category: "shares",
        async load() {
          const data = await list("shares");
          if (data.code !== "ok") throw new Error();
          const smb = data.smb?.state === "managed",
            nfs = data.nfs?.state === "managed";
          return {
            partial: !smb || !nfs,
            hits: [
              ...(smb ? (data.shares ?? []) : []).map((s) =>
                hit("shares", s.name),
              ),
              ...(nfs ? (data.exports ?? []) : []).map((e) =>
                hit("shares", e.path),
              ),
            ],
          };
        },
      },
    );
  return result;
}
