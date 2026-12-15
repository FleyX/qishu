import type { paths } from "../../openapi";
type Disk =
  paths["/api/disks"]["get"]["responses"][200]["content"]["application/json"]["data"]["items"][number];
export function poolDisks(items: Disk[]) {
  return items.filter(
    (d) =>
      d.identity === "known" &&
      d.fingerprint &&
      d.state === "online" &&
      d.nodes.length === 1 &&
      d.nodes[0].kind === "disk" &&
      d.nodes[0].mounts?.length === 0 &&
      !d.nodes[0].targets.length,
  );
}
