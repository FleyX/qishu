import { onBeforeUnmount, onMounted, ref, watch } from "vue";
import { ApiError, request } from "../../api";
import type { paths } from "../../openapi";
import { write } from "../auth/session";

type Inventory =
  paths["/api/disks"]["get"]["responses"][200]["content"]["application/json"]["data"];
type Reply =
  paths["/api/disks/check"]["post"]["responses"][200]["content"]["application/json"]["data"];
type Disk = Inventory["items"][number];

export function useDiskSamples(
  admin: () => boolean,
  fetching: () => boolean,
  load: () => Promise<{ data?: Inventory; isError: boolean }>,
) {
  const samples = ref(new Map<string, Reply>());
  const denied = ref(false);
  const pending = ref(false);
  let controller: AbortController | undefined;
  function clear() {
    controller?.abort();
    samples.value.clear();
    pending.value = false;
  }
  watch(
    denied,
    (lost) => {
      if (lost) clear();
    },
    { flush: "sync" },
  );
  watch(
    admin,
    () => {
      clear();
      denied.value = false;
    },
    { flush: "sync" },
  );
  watch(
    fetching,
    (active) => {
      if (active) clear();
    },
    { flush: "sync" },
  );
  onBeforeUnmount(clear);
  // 主动读取必须由页面进入或刷新按钮发起，查询失效和重新联网只更新清单。
  async function refresh() {
    const allowed = admin();
    const loading = load();
    clear();
    controller = new AbortController();
    const { signal } = controller;
    const { data, isError } = await loading;
    if (
      signal.aborted ||
      isError ||
      !allowed ||
      !admin() ||
      data?.mode !== "native"
    )
      return;
    denied.value = false;
    pending.value = true;
    try {
      // Helper 只有一个磁盘执行槽。失权或页面离开时停止整个队列。
      for (const { name, identity, state, fingerprint } of data.items) {
        if (signal.aborted) return;
        if (
          state !== "online" ||
          identity !== "known" ||
          !fingerprint ||
          !/^[a-f0-9]{64}$/.test(fingerprint)
        )
          continue;
        try {
          const init = await write({ name, fingerprint }, signal);
          if (signal.aborted) return;
          const result = await request<Reply>("disks/check", {
            ...init,
            signal,
          });
          if (!signal.aborted) samples.value.set(name, result);
        } catch (e) {
          if (signal.aborted) return;
          if (e instanceof ApiError && [401, 403].includes(e.status)) {
            clear();
            denied.value = true;
            return;
          }
          samples.value.set(name, { code: "failed", ticket: "" });
        }
      }
    } finally {
      if (!signal.aborted) pending.value = false;
    }
  }
  onMounted(refresh);
  const sample = (disk: Disk) => samples.value.get(disk.name);
  const reading = (disk: Disk) => sample(disk)?.reading ?? disk.health?.last;
  return { refresh, pending, sample, reading, denied };
}
