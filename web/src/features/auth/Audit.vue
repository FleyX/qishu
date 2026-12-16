<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { message } from "./session";
import "element-plus/theme-chalk/el-drawer.css";
import "element-plus/theme-chalk/el-overlay.css";
import { ElButton, ElDrawer } from "element-plus";
import { useI18n } from "vue-i18n";
import { useRoute, useRouter } from "vue-router";
import type { paths } from "../../openapi";
import { request } from "../../api";
import ResourceList from "../../components/ResourceList.vue";
import { accountMessages, accountFilter } from "./accountList";
import "./accountList.css";
const { t: copy } = useI18n({ messages: accountMessages });
type Events =
  paths["/api/audit"]["get"]["responses"][200]["content"]["application/json"]["data"];
const { t, locale, te } = useI18n({ useScope: "global" });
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
const { data, error, isPending, isFetching, refetch } = useQuery({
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

type EventRow = Events[number];
function actionText(row: EventRow) {
  return te(row.action) ? t(row.action) : row.action;
}
function eventText(row: EventRow) {
  return [
    row.actor,
    row.target,
    row.action,
    actionText(row),
    row.result,
    resultText(row),
  ].join(" ");
}
const filters = computed(() => {
  const rows = data.value ?? [];
  return [
    accountFilter(rows, "actor", t("actor"), (r) => r.actor),
    accountFilter(
      rows,
      "result",
      t("result"),
      (r) => r.result,
      (v) => (te(v) ? t(v) + " · " + v : v),
    ),
    accountFilter(rows, "day", copy("day"), (r) =>
      new Date(r.createdAt).toLocaleDateString("sv-SE"),
    ),
  ];
});
const detail = ref<EventRow>();
watch([before, error, data], () => {
  detail.value = undefined;
});
</script>
<template>
  <ResourceList
    :key="String(before)"
    :rows="data ?? []"
    :filters="filters"
    :pending="isPending"
    :error="error ? t(message(error)) : undefined"
    :page-size="50"
    :search-text="eventText"
  >
    <template #actions
      ><div class="account-tools">
        <span>{{ copy("auditNote") }}</span>
        <ElButton v-if="before" @click="router.push('/audit')">{{
          t("latest")
        }}</ElButton>
        <ElButton
          v-if="!error && data?.length === 50"
          @click="router.push({ query: { before: data.at(-1)?.id } })"
          >{{ t("older") }}</ElButton
        >
        <ElButton :loading="isFetching" @click="refetch()">{{
          t("refresh")
        }}</ElButton>
      </div></template
    >
    <template #default="{ rows }"
      ><table class="q-table">
        <thead>
          <tr>
            <th
              v-for="col in ['time', 'actor', 'operation', 'target', 'result']"
              :key="col"
            >
              {{ t(col) }}
            </th>
            <th>{{ copy("detail") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in rows" :key="row.id">
            <td>{{ new Date(row.createdAt).toLocaleString(locale) }}</td>
            <td>{{ row.actor }}</td>
            <td>{{ actionText(row) }}</td>
            <td>{{ row.target }}</td>
            <td>{{ resultText(row) }}</td>
            <td>
              <ElButton link type="primary" @click="detail = row"
                >{{ copy("detail") }} #{{ row.id }}</ElButton
              >
            </td>
          </tr>
        </tbody>
      </table></template
    ></ResourceList
  >
  <ElDrawer
    v-if="!error && detail"
    :model-value="true"
    :title="copy('detail') + ' #' + detail.id"
    size="460px"
    @closed="detail = undefined"
  >
    <dl>
      <dt>{{ t("time") }}</dt>
      <dd>{{ new Date(detail.createdAt).toLocaleString(locale) }}</dd>
      <dt>{{ t("actor") }}</dt>
      <dd>{{ detail.actor }}</dd>
      <dt>{{ t("operation") }}</dt>
      <dd>
        {{ actionText(detail) }}
        <code v-if="actionText(detail) !== detail.action">{{
          detail.action
        }}</code>
      </dd>
      <dt>{{ t("target") }}</dt>
      <dd>{{ detail.target }}</dd>
      <dt>{{ t("result") }}</dt>
      <dd>
        {{ resultText(detail) }}
        <code v-if="resultText(detail) !== detail.result">{{
          detail.result
        }}</code>
      </dd>
    </dl></ElDrawer
  >
</template>
<style scoped>
dl {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: var(--q-gap);
}
dt {
  color: var(--el-text-color-regular);
}
dd {
  overflow-wrap: anywhere;
  margin: 0;
}
code {
  display: block;
}
</style>
