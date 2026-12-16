<script setup lang="ts">
import { computed } from "vue";
import { useMutation, useQuery } from "@tanstack/vue-query";
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { useRoute, useRouter } from "vue-router";
import { request } from "../../api";
import type { paths } from "../../openapi";
import { write, message } from "../auth/session";
import ResourceList from "../../components/ResourceList.vue";
import { operationMessages } from "./operationMessages";

type Rows =
  paths["/api/operations"]["get"]["responses"][200]["content"]["application/json"]["data"];
type Reply =
  paths["/api/operations/{id}/cancel"]["post"]["responses"][200]["content"]["application/json"]["data"];
const { t, locale } = useI18n();
const route = useRoute(),
  router = useRouter();
const statuses = [
  "running",
  "cancelling",
  "cancelled",
  "done",
  "failed",
  "interrupted",
  "unknown",
];
const before = computed(() => String(route.query.before ?? ""));
const { data, error, isPending, isFetching, refetch } = useQuery({
  queryKey: ["operations", before],
  retry: false,
  gcTime: 0,
  queryFn: async ({ signal }) => {
    const rows = await request<Rows>(
      "operations?before=" + encodeURIComponent(before.value),
      { signal },
    );
    if (
      !Array.isArray(rows) ||
      rows.some(
        (r) =>
          typeof r.id !== "string" ||
          !r.id ||
          !Number.isSafeInteger(r.updatedAt) ||
          !Number.isInteger(r.progress) ||
          r.progress < 0 ||
          r.progress > 100 ||
          !statuses.includes(r.status) ||
          ![
            "pending",
            "published",
            "permissions",
            "degraded",
            "stopped",
            "scan_failed",
            "interrupted",
            "unknown",
          ].includes(r.result),
      )
    )
      throw new Error();
    return rows;
  },
});
const { t: copy } = useI18n({ messages: operationMessages });
function state(value: string) {
  return value === "running" ? copy("active") : t(value);
}
const filters = computed(() => [
  {
    key: "status",
    label: t("state"),
    options: statuses.map((value) => ({ value, label: state(value) })),
    matches: (row: Rows[number], value: string) => row.status === value,
  },
]);
const {
  mutate,
  variables: cancelId,
  isSuccess: requested,
  error: failure,
  isPending: busy,
  reset,
} = useMutation({
  mutationFn: async (id: string) => {
    const v = await request<Reply>(
      "operations/" + encodeURIComponent(id) + "/cancel",
      await write({}),
    );
    if (v?.status !== "ok") throw new Error();
  },
  onSettled: () => refetch(),
});
</script>
<template>
  <p v-if="failure && !error" role="alert">
    {{ cancelId }} ·
    {{
      ["offline", "invalid_response", "unavailable"].includes(message(failure))
        ? copy("uncertain")
        : t(message(failure))
    }}
  </p>
  <p v-else-if="requested && !error" role="status">
    {{ cancelId }} · {{ copy("requested") }}
  </p>
  <ResourceList
    :key="before"
    :rows="data ?? []"
    :pending="isPending"
    :error="error ? t(message(error)) : undefined"
    :filters="filters"
    :page-size="50"
    :placeholder="copy('search')"
    :search-text="(row) => [row.id, row.summary?.path].join(' ')"
  >
    <template #actions
      ><div class="actions">
        <div>
          <h1>{{ t("operations") }}</h1>
          {{ copy("inspect") }}
        </div>
        <ElButton
          :disabled="busy"
          :loading="isFetching"
          @click="
            reset();
            refetch();
          "
          >{{ t("refresh") }}</ElButton
        >
        <ElButton v-if="before" @click="router.push('/operations')">{{
          t("latest")
        }}</ElButton>
        <ElButton
          v-if="!error && data?.length === 50"
          @click="router.push({ query: { before: data.at(-1)?.id } })"
          >{{ t("older") }}</ElButton
        >
      </div></template
    >
    <template #default="{ rows }"
      ><table class="q-table">
        <thead>
          <tr>
            <th
              v-for="key in [
                'time',
                'scanId',
                'state',
                'progress',
                'result',
                'operation',
              ]"
              :key="key"
            >
              {{ key === "time" ? copy("updated") : t(key) }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in rows" :key="row.id">
            <td>{{ new Date(row.updatedAt).toLocaleString(locale) }}</td>
            <td>{{ row.id }}</td>
            <td :class="row.status">{{ state(row.status) }}</td>
            <td>
              <progress
                :aria-label="t('progress')"
                :value="row.progress"
                max="100"
              ></progress
              >{{ row.progress }}%
            </td>
            <td class="result">
              <span :class="row.result">{{ t(row.result) }}</span>
              <template v-if="row.summary">
                <div>{{ row.summary.path }}</div>
                <div>{{ t("dir_progress", row.summary) }}</div>
                <div v-if="row.summary.stop">
                  {{ t("dir_" + row.summary.stop) }}
                </div>
                <details>
                  <summary>{{ t("dir_review") }}</summary>
                  <div v-for="(n, k) in row.summary.reasons" :key="k">
                    {{ t("skip_" + k) }} × {{ n }}
                  </div>
                  <div v-if="row.summary.snapshot">
                    {{ row.summary.snapshot }}
                  </div>
                  <div v-for="path in row.summary.failures" :key="path">
                    {{ path }}
                  </div>
                  {{ t("dir_recovery") }}
                </details>
              </template>
            </td>
            <td>
              <ElButton
                v-if="row.status === 'running'"
                :disabled="busy"
                @click="mutate(row.id)"
                >{{ t("cancel") }}</ElButton
              >
            </td>
          </tr>
        </tbody>
      </table></template
    ></ResourceList
  >
</template>

<style scoped>
.actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}
h1 {
  font-size: 23px;
  margin: 0 0 4px;
}
.actions div {
  margin-inline-end: auto;
}
table {
  table-layout: fixed;
}
th:nth-child(4) {
  width: 12%;
}
th:nth-child(5) {
  width: 25%;
}
th:last-child {
  width: 128px;
}
progress {
  display: block;
  max-width: 100%;
  accent-color: var(--el-color-primary);
}
.done {
  color: var(--el-color-success);
}
.failed,
[role="alert"] {
  color: var(--el-color-danger);
}
.unknown,
.interrupted {
  color: var(--el-color-warning);
}
.result {
  overflow-wrap: anywhere;
  white-space: normal;
  max-width: 30em;
}
summary {
  cursor: pointer;
}
</style>
