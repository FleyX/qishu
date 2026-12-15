<script setup lang="ts">
import { computed } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { useRoute, useRouter } from "vue-router";
import type { paths } from "../../openapi";
import { request } from "../../api";
import AdminList from "../../components/ResultList.vue";
type Events =
  paths["/api/audit"]["get"]["responses"][200]["content"]["application/json"]["data"];
const { t, locale, te } = useI18n();
function resultText(row: Events[number]) {
  if (
    ["previewExpansion", "expandPool", "inspectExpansion"].includes(row.action)
  ) {
    for (const prefix of ["expand_", "transfer_"])
      if (te(prefix + row.result)) return t(prefix + row.result);
  }
  if (
    [
      "inspectFeatures",
      "previewPoolDestroy",
      "destroyPool",
      "previewUpgrade",
      "upgradePool",
      "scanPools",
      "transferPool",
      "previewTransfer",
    ].includes(row.action) &&
    te("transfer_" + row.result)
  )
    return t("transfer_" + row.result);
  if (
    ["createPool", "previewPoolCreation"].includes(row.action) &&
    te("pool_" + row.result)
  )
    return t("pool_" + row.result);
  if (
    row.action === "initializeDisk" ||
    row.action === "previewInitialization"
  ) {
    const key = "init_" + row.result;
    if (te(key)) return t(key);
  }
  if (row.action === "replaceDisk" || row.action === "previewReplacement") {
    const key = "replacementAudit_" + row.result;
    if (te(key)) return t(key);
  }
  return te(row.result) ? t(row.result) : row.result;
}
const route = useRoute(),
  router = useRouter();
const before = computed(() => route.query.before);
const { data, error, isPending, refetch } = useQuery({
  queryKey: ["audit", before],
  retry: false,
  gcTime: 0,
  refetchOnReconnect: false,
  queryFn: async ({ signal }) => {
    const rows = await request<Events>(
      before.value
        ? "audit?before=" + encodeURIComponent(String(before.value))
        : "audit",
      { signal },
    );
    if (
      !Array.isArray(rows) ||
      rows.some(
        (r) =>
          !Number.isSafeInteger(r.id) ||
          !Number.isFinite(r.createdAt) ||
          [r.actor, r.target, r.action, r.result].some(
            (v) => typeof v !== "string",
          ),
      )
    )
      throw new Error();
    return rows;
  },
});
</script>
<template>
  <AdminList
    :pending="isPending"
    :error="error"
    :empty="!data?.length"
    @refresh="refetch()"
  >
    <template #actions>
      <ElButton v-if="before" @click="router.push('/audit')">{{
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
          v-for="col in ['time', 'actor', 'operation', 'target', 'result']"
          :key="col"
        >
          {{ t(col) }}
        </th>
      </tr>
    </thead>
    <tbody>
      <tr v-for="row in data" :key="row.id">
        <td>{{ new Date(row.createdAt).toLocaleString(locale) }}</td>
        <td>{{ row.actor }}</td>
        <td>{{ te(row.action) ? t(row.action) : row.action }}</td>
        <td>{{ row.target }}</td>
        <td>{{ resultText(row) }}</td>
      </tr>
    </tbody>
  </AdminList>
</template>
