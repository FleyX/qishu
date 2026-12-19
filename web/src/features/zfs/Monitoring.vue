<script setup lang="ts">
import { computed, ref } from "vue";
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { useQuery } from "@tanstack/vue-query";
import { request, ApiError } from "../../api";
import type { paths } from "../../openapi";
import { useCapacity } from "./capacity";

type Snapshot =
  paths["/api/zfs/monitor"]["get"]["responses"][200]["content"]["application/json"]["data"];
const capacity = useCapacity();
const { t, locale } = useI18n();
const open = ref(false);
const { data, error, isFetching, refetch } = useQuery({
  queryKey: ["zfs/monitor"],
  enabled: open,
  retry: false,
  networkMode: "always",
  refetchOnReconnect: false,
  gcTime: 0,
  refetchOnWindowFocus: false,
  queryFn: async ({ signal }) => {
    const result = await request<Snapshot>("zfs/monitor", { signal });
    if (
      !Array.isArray(result.events.items) ||
      ![result.arc.state, result.events.state].every((s) =>
        ["ok", "partial", "unavailable", "failed"].includes(s),
      )
    )
      throw new Error();
    return result;
  },
});
const failure = computed(() => {
  const e = error.value;
  if (e instanceof ApiError) {
    if (e.status === 401) return "unauthorized";
    if (e.status === 403) return "forbidden";
    if (e.status === 404) return "not_found";
    if (e.status === 0) return "offline";
  }
  return "sourceFailed";
});
const rate = computed(() => {
  const { hits, misses } = data.value?.arc ?? {};
  if (hits === undefined || misses === undefined || hits + misses === 0)
    return t("unknown");
  return (hits / (hits + misses)).toLocaleString(locale.value, {
    style: "percent",
    maximumFractionDigits: 2,
  });
});
const timestamp = computed(
  () =>
    new Intl.DateTimeFormat(locale.value, {
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
      fractionalSecondDigits: 3,
    }),
);
const states = {
  partial: "sourcePartial",
  failed: "sourceFailed",
  unavailable: "sourceUnavailable",
};
function resource(item: Snapshot["events"]["items"][number]) {
  if (!item.pool) return t("poolUnlinked");
  const position = item.position ?? (item.unlinked ? t("poolUnlinked") : "");
  return position ? [item.pool, position].join(" / ") : item.pool;
}
function toggle(e: Event) {
  open.value = (e.target as HTMLDetailsElement).open;
}
</script>
<template>
  <details @toggle="toggle">
    <summary>{{ t("zfsMonitor") }}</summary>
    <div v-if="open" :aria-busy="isFetching">
      <ElButton :loading="isFetching" @click="refetch()">{{
        t("refresh")
      }}</ElButton>
      <span v-if="isFetching" role="status">{{ t("fetching") }}</span>
      <p v-else-if="error" role="alert">{{ t(failure) }}</p>
      <template v-else-if="data">
        <h3>ARC</h3>
        <p v-if="data.arc.state !== 'ok'" role="status">
          {{ t(states[data.arc.state]) }}
        </p>
        <dl v-if="['ok', 'partial'].includes(data.arc.state)">
          <div>
            <dt>{{ t("arcSize") }}</dt>
            <dd>
              {{ capacity(data.arc.size) }} / {{ capacity(data.arc.target) }}
            </dd>
          </div>
          <div>
            <dt>{{ t("arcHits") }}</dt>
            <dd>
              {{ data.arc.hits?.toLocaleString(locale) ?? t("unknown") }} /
              {{ data.arc.misses?.toLocaleString(locale) ?? t("unknown") }}
            </dd>
          </div>
          <div>
            <dt>{{ t("arcRate") }}</dt>
            <dd>{{ rate }}</dd>
          </div>
        </dl>
        <h3>{{ t("poolEvents") }}</h3>
        <p v-if="data.events.state !== 'ok'" role="status">
          {{ t(states[data.events.state]) }}
        </p>
        <p v-else-if="!data.events.items.length">{{ t("eventsEmpty") }}</p>
        <div
          v-if="data.events.items.length"
          class="events"
          tabindex="0"
          role="region"
          :aria-label="t('poolEvents')"
        >
          <table>
            <thead>
              <tr>
                <th>{{ t("time") }}</th>
                <th>{{ t("eventClass") }}</th>
                <th>{{ t("eventResource") }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(item, i) in data.events.items" :key="i">
                <td>{{ timestamp.format(item.at) }}</td>
                <td>
                  {{ item.class === "other" ? t("eventOther") : item.class }}
                </td>
                <td>
                  {{ resource(item) }}
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>
    </div>
  </details>
</template>
<style scoped>
summary {
  cursor: pointer;
  padding: 14px 0;
}
dl {
  display: flex;
  flex-wrap: wrap;
  gap: 24px;
}
dt {
  color: var(--el-text-color-secondary);
}
dd {
  margin: 6px 0;
  font-variant-numeric: tabular-nums;
}
.events {
  overflow: auto;
  max-height: 45vh;
}
table {
  width: 100%;
  text-align: left;
  white-space: nowrap;
  border-collapse: collapse;
}
th,
td {
  padding: 10px 12px;
  border-bottom: 1px solid var(--el-border-color);
}
th {
  position: sticky;
  top: 0;
  background: var(--el-bg-color);
}
</style>
