<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import { useQuery } from "@tanstack/vue-query";
import { useI18n } from "vue-i18n";
import { ElButton } from "element-plus";
import ResourceList from "../../components/ResourceList.vue";
import { request, ApiError } from "../../api";
import type { paths } from "../../openapi";
import { protectionMessages } from "./protectionMessages";
type Overview =
  paths["/api/protection"]["get"]["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ cloud?: boolean; initialOpen?: boolean }>();
const { t, locale } = useI18n();
const { t: label } = useI18n({ messages: protectionMessages });
const emit = defineEmits<{ denied: [] }>();
const expanded = ref(!!props.initialOpen);
const { data, isFetching, error, refetch } = useQuery({
  queryKey: ["protection"],
  enabled: expanded,
  gcTime: 0,
  retry: false,
  networkMode: "always",
  refetchOnReconnect: false,
  refetchOnWindowFocus: false,
  queryFn: ({ signal }) => request<Overview>("protection", { signal }),
});
watch(error, (e) => {
  if (e instanceof ApiError && [401, 403].includes(e.status)) emit("denied");
});
const rows = computed(() =>
  props.cloud
    ? (data.value?.cloud.map((plan) => ({ ...plan, dataset: "" })) ?? [])
    : (data.value?.rows.flatMap((row) =>
        row.plans
          .filter((plan) => ["local", "push", "pull"].includes(plan.kind))
          .map((plan) => ({ ...plan, dataset: row.dataset })),
      ) ?? []),
);
function date(at: number) {
  return at ? new Date(at).toLocaleString(locale.value) : t("unknown");
}
function resultKey(value: string) {
  return ["success", "failed", "stopped"].includes(value) ? value : "unknown";
}
function result(value: string) {
  return t(value === "stopped" ? "runStopped" : resultKey(value));
}
</script>
<template>
  <details
    :open="expanded"
    @toggle="expanded = ($event.target as HTMLDetailsElement).open"
  >
    <summary>{{ label("transfer") }}</summary>
    <template v-if="expanded">
      <ElButton :loading="isFetching" @click="refetch()">{{
        t("refresh")
      }}</ElButton>
      <p>{{ t(cloud ? "poCloud" : "poNote") }}</p>
      <ResourceList
        :rows="rows"
        :pending="isFetching"
        :error="
          error
            ? t(
                error instanceof ApiError && [401, 403].includes(error.status)
                  ? 'forbidden'
                  : 'poError',
              )
            : ''
        "
        :partial="
          data?.partial
            ? [t('poPartial'), ...data.failed, ...data.skipped].join(' · ')
            : ''
        "
        :search-text="
          (p) => [p.timer, p.dataset, p.target, ...(p.rules ?? [])].join(' ')
        "
        :search-target="(p) => p.timer"
        :filters="[
          {
            key: 'result',
            label: label('result'),
            options: ['success', 'failed', 'stopped', 'unknown'].map(
              (value) => ({ value, label: result(value) }),
            ),
            matches: (p, v) => resultKey(p.result) === v,
          },
        ]"
        v-slot="{ rows: visible }"
      >
        <table class="q-table">
          <thead>
            <tr>
              <th>{{ t("poPlans") }}</th>
              <th v-if="!cloud">{{ t("rep_source") }}</th>
              <th v-if="!cloud">{{ t("rep_target") }}</th>
              <th>{{ label("result") }}</th>
              <th>{{ t("poSuccess") }}</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="p in visible"
              :key="p.dataset + p.timer"
              :data-search-target="p.timer"
            >
              <td>
                <RouterLink
                  :to="{ path: '/tasks', query: { timer: p.timer } }"
                  >{{ p.timer }}</RouterLink
                >
                <div>
                  {{ t("poKind_" + p.kind) }} ·
                  {{ (p.rules ?? []).join(" · ") }}
                </div>
              </td>
              <td v-if="!cloud">
                {{ (p.kind === "pull" ? p.target : p.dataset) || t("unknown") }}
              </td>
              <td v-if="!cloud">
                {{ (p.kind === "pull" ? p.dataset : p.target) || t("unknown") }}
              </td>
              <td>
                <strong :class="{ failed: p.result === 'failed' }">{{
                  result(p.result)
                }}</strong>
                · {{ date(p.at) }}
                <div v-if="p.partial">{{ t("poPartial") }}</div>
                <div v-if="p.manualFailure">
                  {{ t("poManual") }} · {{ date(p.manualFailure) }}
                </div>
              </td>
              <td>{{ date(p.success) }}</td>
            </tr>
          </tbody>
        </table>
      </ResourceList>
    </template>
  </details>
</template>
<style scoped>
details {
  margin: var(--q-gap) 0;
}
summary {
  cursor: pointer;
  color: var(--el-color-primary);
  margin-bottom: 12px;
}
.failed {
  color: var(--el-color-danger);
}
</style>
