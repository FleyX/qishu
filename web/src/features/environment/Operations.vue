<script setup lang="ts">
import { computed } from "vue";
import { useMutation, useQuery } from "@tanstack/vue-query";
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { useRoute, useRouter } from "vue-router";
import { request } from "../../api";
import type { paths } from "../../openapi";
import { write, message } from "../auth/session";
import ResultList from "../../components/ResultList.vue";

type Rows =
  paths["/api/operations"]["get"]["responses"][200]["content"]["application/json"]["data"];
type Reply =
  paths["/api/operations/{id}/cancel"]["post"]["responses"][200]["content"]["application/json"]["data"];
const { t, locale } = useI18n();
const route = useRoute(),
  router = useRouter();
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
          ![
            "running",
            "cancelling",
            "cancelled",
            "done",
            "failed",
            "interrupted",
            "unknown",
          ].includes(r.status) ||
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
const {
  mutate,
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
  <p v-if="failure" role="alert">{{ t(message(failure)) }}</p>
  <ResultList
    :pending="isPending"
    :refreshing="isFetching"
    :error="error"
    :empty="!data?.length"
    @refresh="
      reset();
      refetch();
    "
  >
    <template #actions>
      <ElButton v-if="before" @click="router.push('/operations')">{{
        t("latest")
      }}</ElButton>
      <ElButton
        v-if="!error && data?.length === 50"
        @click="router.push({ query: { before: data.at(-1)?.id } })"
        >{{ t("older") }}</ElButton
      >
    </template>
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
          {{ t(key) }}
        </th>
      </tr>
    </thead>
    <tbody>
      <tr v-for="row in data" :key="row.id">
        <td>{{ new Date(row.updatedAt).toLocaleString(locale) }}</td>
        <td>{{ row.id }}</td>
        <td>{{ t(row.status) }}</td>
        <td>{{ row.progress }}%</td>
        <td class="result">
          {{ t(row.result) }}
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
              <div v-if="row.summary.snapshot">{{ row.summary.snapshot }}</div>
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
  </ResultList>
</template>

<style scoped>
.result {
  overflow-wrap: anywhere;
  white-space: normal;
  max-width: 30em;
}
summary {
  cursor: pointer;
}
</style>
