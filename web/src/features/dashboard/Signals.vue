<script setup lang="ts">
import { computed } from "vue";
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { Warning, WarningFilled } from "@element-plus/icons-vue";
import { useI18n } from "vue-i18n";
import type { paths } from "../../openapi";
import { ApiError, request } from "../../api";
import { problem } from "../network/query";
import { messages } from "./messages";
type Data<P extends keyof paths> = paths[P] extends {
  get: {
    responses: { 200: { content: { "application/json": { data: infer T } } } };
  };
}
  ? T
  : never;
type Sensors = Data<"/api/dashboard/sensors">;
type Protection = Data<"/api/protection">;
const props = defineProps<{
  sensors?: Sensors;
  live?: boolean;
  protection?: boolean;
}>();
const { t, locale } = useI18n();
const { t: label } = useI18n({ messages });
const client = useQueryClient();
const session = client.getQueryData(["session"]);
const options = {
  gcTime: 0,
  retry: false,
  networkMode: "always" as const,
  staleTime: 1000,
};
function poll(e: unknown) {
  if (e instanceof ApiError && [401, 403].includes(e.status)) return false;
  return 60000;
}
async function read<P extends "/api/tasks/failures" | "/api/dashboard/sensors">(
  path: P,
  signal: AbortSignal,
) {
  try {
    return await request<Data<P>>(path.slice(5), {
      signal: AbortSignal.any([signal, AbortSignal.timeout(10000)]),
    });
  } catch (e) {
    if (!signal.aborted && e instanceof ApiError && e.status === 401)
      client.setQueryData(["session"], null);
    throw e;
  }
}
const { data: cached, error: sensorError } = useQuery<Sensors>({
  ...options,
  queryKey: ["cachedSensors", session],
  enabled: computed(() => !props.live),
  refetchInterval: (q) => poll(q.state.error),
  queryFn: async ({ signal }) => {
    const data = await read("/api/dashboard/sensors", signal);
    if (!Array.isArray(data)) throw new Error();
    return data;
  },
});
const { data: runs, error: runError } = useQuery<{
  failures: Data<"/api/tasks/failures">;
}>({
  ...options,
  queryKey: ["failures", "widget", session],
  refetchInterval: (q) => poll(q.state.error),
  queryFn: async ({ signal }) => {
    const failures = await read("/api/tasks/failures", signal);
    if (
      !Array.isArray(failures) ||
      failures.some(
        (r) => !r.timer || !Number.isSafeInteger(r.ended) || r.ended <= 0,
      )
    )
      throw new Error();
    return { failures };
  },
});
// 仅关联已显示的保护组件，不能为了分类额外读取池或猜测任务类型。
const { data: overview, error: protectionError } = useQuery<{
  protection: Protection;
}>({
  queryKey: computed(() =>
    props.protection
      ? ["protection", "widget", session]
      : ["inactiveProtection", session],
  ),
  enabled: false,
  gcTime: 0,
});
const plans = computed(() => {
  const o =
    props.protection && !protectionError.value
      ? overview.value?.protection
      : undefined;
  return o ? [...o.cloud, ...o.rows.flatMap((r) => r.plans)] : [];
});
const failures = computed(() => {
  const rows = runError.value ? [] : [...(runs.value?.failures ?? [])];
  for (const p of plans.value)
    if (
      p.result === "failed" &&
      p.at &&
      !rows.some((r) => r.timer === p.timer && r.ended === p.at)
    )
      rows.push({ timer: p.timer, ended: p.at });
  return rows.map((r) => ({
    ...r,
    replication: plans.value.some(
      (p) => p.timer === r.timer && ["local", "push", "pull"].includes(p.kind),
    ),
  }));
});
const sensors = computed(() =>
  props.live ? props.sensors : sensorError.value ? undefined : cached.value,
);
const readings = computed(
  () =>
    sensors.value?.filter(
      (s) =>
        s.alarm ||
        s.health?.last?.state === "bad" ||
        (s.health?.last?.celsius ?? -Infinity) >= 50,
    ) ?? [],
);
const count = computed(() => failures.value.length + readings.value.length);
const incomplete = computed(
  () =>
    !sensors.value?.length ||
    sensors.value.some((s) =>
      s.health
        ? s.health.last?.celsius === undefined ||
          s.health.last.state === "unknown"
        : s.state !== "ok",
    ),
);
function stamp(at: number) {
  return new Date(at).toLocaleString(locale.value, { hour12: false });
}
</script>
<template>
  <div class="signals" role="status">
    <strong v-if="count">{{ label("review", { count }) }}</strong>
    <RouterLink
      v-for="r in failures"
      :key="r.timer + r.ended"
      :to="{ path: '/tasks', query: { timer: r.timer } }"
      class="issue"
    >
      <WarningFilled /><b>{{
        label(r.replication ? "replicationFailed" : "archived")
      }}</b
      >{{ r.timer }} <small>{{ stamp(r.ended) }}</small>
    </RouterLink>
    <template v-for="s in readings" :key="s.name">
      <RouterLink
        v-if="s.health?.last"
        :to="{ path: '/disks', query: { device: s.name } }"
        class="issue heat"
        ><Warning /><b>{{
          label(s.health.last.state === "bad" ? "historyBad" : "hot")
        }}</b
        >{{ s.name }}
        <span v-if="s.health.last.celsius !== undefined"
          >{{ s.health.last.celsius }} °C</span
        ><small>{{ stamp(s.health.last.at) }}</small></RouterLink
      >
      <strong v-else class="heat"
        >{{ s.name }} · {{ t("thermalAlarm") }} {{ s.celsius }} °C
        {{ s.at ? stamp(s.at) : "" }}</strong
      >
    </template>
    <small v-if="runError"
      >{{ label("failedRuns") }} ·
      {{ t(problem(runError, "sourceFailed")) }}</small
    >
    <small v-if="sensorError && !live"
      >{{ t("temperature") }} ·
      {{ t(problem(sensorError, "sourceFailed")) }}</small
    >
    <small v-else-if="!sensors || (!runs && !runError)">{{
      t("fetching")
    }}</small>
    <small v-else-if="incomplete"
      >{{ t("temperature") }} · {{ t("incompleteData") }}</small
    >
    <small v-else-if="!count && !runError">{{ label("limited") }}</small>
  </div>
</template>
<style scoped>
.signals,
.issue {
  display: flex;
  align-items: center;
  gap: 8px 12px;
  flex-wrap: wrap;
  overflow-wrap: anywhere;
}
.signals {
  border-block: 1px solid var(--el-border-color);
  padding: 10px var(--q-pad);
  background: var(--el-bg-color);
  margin-bottom: var(--q-gap);
}
.issue {
  flex: 1 1 380px;
  text-decoration: none;
  color: var(--el-color-danger);
  padding: 5px 0;
}
.issue:hover {
  text-decoration: underline;
}
.heat {
  color: var(--el-color-warning);
}
small {
  color: var(--el-text-color-regular);
}
svg {
  width: 18px;
  height: 18px;
}
</style>
