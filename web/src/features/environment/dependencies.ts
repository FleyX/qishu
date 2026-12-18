import { useRouter } from "vue-router";
import { useQuery, useQueryClient, useMutation } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import { request } from "../../api";
import type { paths } from "../../openapi";
import { write } from "../auth/session";
type Snapshot =
  paths["/api/environment"]["get"]["responses"][200]["content"]["application/json"]["data"];
const dependencies = {
  zfs: "zfsutils-linux",
  smb: "samba",
  nfs: "nfs-kernel-server",
  rclone: "rclone",
  smart: "smartmontools",
};
const states = ["ok", "missing", "broken", "unknown", "inactive"];
async function read(init: RequestInit) {
  const v = await request<Snapshot>("environment", init);
  if (
    !["mock", "native"].includes(v.mode) ||
    typeof v.system !== "string" ||
    v.privilege !== "ordinary" ||
    typeof v.stale !== "boolean" ||
    !Number.isSafeInteger(v.scannedAt) ||
    (v.helper !== undefined && typeof v.helper !== "boolean") ||
    typeof v.failed !== "boolean" ||
    !Array.isArray(v.software) ||
    v.software.some(
      (row) =>
        !row.name ||
        !["base", "optional"].includes(row.category) ||
        !states.includes(row.state) ||
        !Array.isArray(row.features) ||
        row.features.some((f) => typeof f !== "string") ||
        (row.checks !== undefined &&
          (!Array.isArray(row.checks) ||
            row.checks.some((c) => !states.includes(c.state) || !c.name))),
    ) ||
    !Array.isArray(v.resources) ||
    v.resources.some(
      (r) =>
        !["zfs", "smb", "nfs", "rclone", "timers"].includes(r.name) ||
        ![
          "manageable",
          "partial",
          "readonly",
          "unavailable",
          "missing",
        ].includes(r.state) ||
        ![
          "observed",
          "incomplete",
          "unreadable",
          "absent",
          "simulated",
        ].includes(r.reason) ||
        (r.count !== undefined &&
          (!Number.isSafeInteger(r.count) || r.count < 0)) ||
        (r.dependency !== undefined && typeof r.dependency !== "string") ||
        (r.installed !== undefined && typeof r.installed !== "boolean"),
    )
  )
    throw new Error();
  return v;
}
export function useDependencies(props: { disconnected?: boolean }) {
  const router = useRouter();
  const install = useMutation({
    mutationFn: async (names: (keyof typeof dependencies)[]) => {
      const body: paths["/api/packages"]["post"]["requestBody"]["content"]["application/json"] =
        { action: "install", names };
      await request("packages", await write(body));
    },
    onSuccess: () => {
      if (!props.disconnected) return router.push("/packages");
    },
    retry: false,
  });
  const { session, data, error, isFetching, isPending, refetch, expired } =
    useSnapshot();
  const canScan = computed(
    () =>
      !props.disconnected &&
      !session?.observation &&
      session?.role === "admin" &&
      data.value?.helper !== undefined &&
      !error.value,
  );
  const toolsMissing = computed(() =>
    [
      "apt",
      "python3",
      "python3-minimal",
      "python3-apt",
      "dpkg",
      "sqv",
      "debian-archive-keyring",
    ].some(
      (name) =>
        data.value?.software.find((row) => row.name === name)?.state !== "ok",
    ),
  );
  const eligible = computed(() => {
    const snapshot = data.value;
    const result = new Map<string, keyof typeof dependencies>();
    if (
      !canScan.value ||
      toolsMissing.value ||
      !snapshot?.helper ||
      snapshot.mode !== "native" ||
      snapshot.stale ||
      snapshot.failed ||
      expired.value
    )
      return result;
    if (
      snapshot.software.some(
        (row) => row.name === dependencies.smart && row.state === "missing",
      )
    )
      result.set(dependencies.smart, "smart");
    for (const row of snapshot.resources) {
      if (
        row.name === "timers" ||
        row.installed !== false ||
        row.state !== "missing" ||
        row.reason !== "absent"
      )
        continue;
      const name = dependencies[row.name];
      if (
        snapshot.software.some((s) => s.name === name && s.state === "missing")
      )
        result.set(name, row.name);
    }
    return result;
  });
  function preview(name: string) {
    const feature = eligible.value.get(name);
    if (feature) install.mutate([feature]);
  }
  return {
    data,
    error,
    isPending,
    refetch,
    isFetching,
    install,
    expired,
    canScan,
    toolsMissing,
    eligible,
    preview,
    dependencies,
  };
}
export function useSnapshot(requireSession = false) {
  const client = useQueryClient();
  const session = client.getQueryData<{ role: string; observation?: boolean }>([
    "session",
  ]);
  const queryKey = ["environment", session];
  const { data, error, isPending, refetch, isFetching } = useQuery({
    queryKey,
    enabled: !requireSession || !!session,
    gcTime: 0,
    retry: false,
    queryFn: ({ signal }) => read({ signal }),
  });
  const expired = ref(true);
  watch(
    data,
    (snapshot, _, cleanup) => {
      expired.value = !snapshot || snapshot.stale || snapshot.failed;
      if (!snapshot || expired.value) return;
      const remaining = snapshot.scannedAt + 300000 - Date.now();
      if (remaining <= 0) {
        expired.value = true;
        return;
      }
      const timer = setTimeout(
        () => {
          expired.value = true;
        },
        Math.min(remaining, 300000),
      );
      cleanup(() => clearTimeout(timer));
    },
    { immediate: true },
  );
  return { session, data, error, isFetching, isPending, refetch, expired };
}
