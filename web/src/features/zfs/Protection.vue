<script setup lang="ts">
import { useQuery } from "@tanstack/vue-query";
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { ApiError, request } from "../../api";
import type { paths } from "../../openapi";
import ProtectionPlans from "./ProtectionPlans.vue";
type Overview =
  paths["/api/protection"]["get"]["responses"][200]["content"]["application/json"]["data"];
const { t, locale } = useI18n();
const { data, error, isFetching, refetch } = useQuery({
  queryKey: ["protection"],
  gcTime: 0,
  retry: false,
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
  queryFn: ({ signal }) => request<Overview>("protection", { signal }),
});
function date(ms: number) {
  return new Date(ms).toLocaleString(locale.value);
}
</script>
<template>
  <section class="protection">
    <header>
      <span>{{ t("poNote") }}</span><ElButton
        :loading="isFetching"
        @click="refetch()"
        >{{ t("refresh") }}</ElButton
      >
    </header>
    <p role="status" v-if="isFetching">{{ t("loading") }}</p>
    <p role="alert" v-else-if="error">
      {{
        t(
          error instanceof ApiError && [401, 403].includes(error.status)
            ? "forbidden"
            : "poError",
        )
      }}
    </p>
    <template v-else-if="data">
      <p role="alert" v-if="data.partial">{{ t("poPartial") }}</p>
      <p v-if="data.skipped.length">
        {{ t("poSkip") }} · {{ data.skipped.join(", ") }}
      </p>
      <p v-if="data.failed.length">
        {{ t("snapshotFailed", { names: data.failed.join(", ") }) }}
      </p>
      <p v-if="!data.rows.length && !data.partial">{{ t("empty") }}</p>
      <table v-if="data.rows.length">
        <thead>
          <tr>
            <th>{{ t("datasets") }}</th>
            <th>{{ t("poPoints") }}</th>
            <th>{{ t("poPlans") }}</th>
            <th>{{ t("drill") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in data.rows" :key="r.dataset">
            <td>
              <strong>{{ r.dataset }}</strong>
              <div>{{ t("po_" + r.state) }}</div>
              <strong
                v-if="
                  r.plans.some(
                    (p) =>
                      ['local', 'push', 'pull'].includes(p.kind) &&
                      p.result === 'failed',
                  )
                "
                class="danger"
                >{{ t("poFailure") }}</strong
              >
            </td>
            <td>
              <RouterLink
                v-if="r.count"
                :to="{ path: '/zfs/snapshots', query: { dataset: r.dataset } }"
                >{{ r.count }} · {{ r.latest }}</RouterLink
              >
              <span v-else>{{ r.state === "unknown" ? t("unknown") : 0 }}</span>
              <div v-if="r.latest">{{ date(r.created) }}</div>
              <details v-if="r.copies.length">
                <summary>{{ t("po_copy") }} · {{ r.copies.length }}</summary>
                <div v-for="copy in r.copies" :key="copy">{{ copy }}</div>
              </details>
            </td>
            <td>
              <ProtectionPlans :plans="r.plans" /><span
                v-if="!r.plans.length"
                >{{ t(data.partial ? "unknown" : "poNoPlans") }}</span
              >
            </td>
            <td>
              <strong
                v-if="
                  !r.drills.some(
                    (d) => d.current && d.end && d.result === 'verified',
                  )
                "
                >{{ t("poUnverified") }}</strong
              >
              <article v-for="d in r.drills" :key="d.point + d.at + d.end">
                <b>{{ d.point }}</b>
                <div>{{ t("poStart") }} · {{ date(d.at) }}</div>
                <div>
                  {{ t("poEnd") }} · {{ d.end ? date(d.end) : t("unknown") }}
                </div>
                <div>
                  {{ t("drill_" + d.result) }} ·
                  {{ t(d.readable ? "drillReadable" : "drillUnread") }}
                </div>
                <div>
                  {{ t("sample_" + d.integrity) }} · {{ t("poSamples") }}
                  {{ d.samples }}
                </div>
                <strong v-if="!d.current">{{ t("drillPast") }}</strong>
              </article>
            </td>
          </tr>
        </tbody>
      </table>
      <template v-if="data.cloud.length"
        ><h3>{{ t("cloud") }}</h3>
        <p>{{ t("poCloud") }}</p>
        <ProtectionPlans :plans="data.cloud"
      /></template>
    </template>
  </section>
</template>
<style scoped>
.protection {
  overflow-wrap: anywhere;
  line-height: 1.6;
}
header {
  display: flex;
  align-items: center;
  gap: 24px;
  justify-content: space-between;
  margin-bottom: 16px;
}
table {
  width: 100%;
  table-layout: fixed;
  border-collapse: collapse;
}
th,
td {
  text-align: left;
  vertical-align: top;
  padding: 12px;
  border-bottom: 1px solid var(--el-border-color);
}
th:first-child {
  width: 18%;
}
th:nth-child(3) {
  width: 32%;
}
summary {
  cursor: pointer;
  color: var(--el-color-primary);
}
article + article {
  margin-top: 12px;
}
.danger {
  color: var(--el-color-danger);
}
</style>
