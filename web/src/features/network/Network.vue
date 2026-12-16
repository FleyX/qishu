<script setup lang="ts">
import { useI18n } from "vue-i18n";
import ResourceList from "../../components/ResourceList.vue";
import { computed } from "vue";
import type { paths } from "../../openapi";
import Listeners from "./Listeners.vue";
import { useNetwork, problem } from "./query";
defineProps<{ admin: boolean }>();
const { t, locale } = useI18n();
const { data, error, isPending } = useNetwork("/api/network");
type Link =
  paths["/api/network"]["get"]["responses"][200]["content"]["application/json"]["data"]["interfaces"][number];
const { t: local } = useI18n({
  messages: {
    "zh-CN": { link: "链路状态", find: "接口、地址或 MAC" },
    en: { link: "Link state", find: "Interface, address or MAC" },
  },
});
const filters = computed(() => [
  {
    key: "state",
    label: local("link"),
    options: [...new Set(data.value?.interfaces.map((n) => n.state ?? "?"))]
      .sort()
      .map((value) => ({ value, label: value === "?" ? unknown() : value })),
    matches: (row: Link, value: string) => (row.state ?? "?") === value,
  },
]);
const unknown = () => t("scan_unavailable");
function list(values?: string[]) {
  return values?.join("\n") || (values ? t("empty") : unknown());
}
function defaults(routes?: string[]) {
  return list(routes?.filter((line) => /^default(?:\s|$)/.test(line)));
}
function pair(values?: number[], unit = "") {
  if (values?.length !== 2) return unknown();
  return values
    .map(
      (n) =>
        n.toLocaleString(locale.value, { maximumFractionDigits: 2 }) + unit,
    )
    .join(" / ");
}
</script>
<template>
  <h1>{{ t("networkStatus") }}</h1>
  <section class="network-view">
    <p v-if="isPending" role="status">{{ t("fetching") }}</p>
    <p v-else-if="error" role="alert">{{ t(problem(error, "netFailure")) }}</p>
    <template v-else-if="data">
      <p>{{ t("netHint") }}</p>
      <ResourceList
        :rows="data.interfaces"
        :placeholder="local('find')"
        :search-text="
          (n) =>
            [
              n.name,
              n.mac,
              n.kind,
              n.master,
              n.parent,
              ...(n.addresses ?? []),
            ].join(' ')
        "
        :filters="filters"
        v-slot="{ rows }"
      >
        <table class="q-table">
          <thead>
            <tr>
              <th>{{ t("netLink") }}</th>
              <th>{{ t("netTopology") }}</th>
              <th>{{ t("netAddr") }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="n in rows" :key="n.index">
              <td>
                <strong>{{ n.name }}</strong> · {{ n.state ?? unknown()
                }}<br />MAC {{ n.mac ?? unknown() }} · MTU
                {{ n.mtu ?? unknown() }}<br />{{ t("netSpeed") }}
                {{ n.speedMbps ? n.speedMbps + " Mb/s" : unknown() }}
              </td>
              <td>
                {{ n.kind ?? "—" }} {{ n.vlan }}
                <div v-if="n.master">{{ t("netMaster") }} {{ n.master }}</div>
                <div v-if="n.parent">{{ t("netParent") }} {{ n.parent }}</div>
              </td>
              <td>{{ list(n.addresses) }}</td>
            </tr>
          </tbody>
        </table>

        <h2>{{ t("netTraffic") }}</h2>
        <table class="q-table">
          <thead>
            <tr>
              <th
                v-for="k in [
                  'netLink',
                  'netRates',
                  'netTotal',
                  'netErrors',
                  'netDrops',
                ]"
                :key="k"
              >
                {{ t(k) }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="n in rows" :key="n.index">
              <td>{{ n.name }}</td>
              <td>{{ pair(n.rates, " B/s") }}</td>
              <td>{{ pair(n.bytes, " B") }}</td>
              <td>{{ pair(n.errors) }}</td>
              <td>{{ pair(n.dropped) }}</td>
            </tr>
          </tbody>
        </table>
      </ResourceList>
      <h2>{{ t("netGateway") }}</h2>
      <table class="q-table">
        <tbody>
          <tr>
            <th>IPv4</th>
            <td>{{ defaults(data.ipv4) }}</td>
          </tr>
          <tr>
            <th>IPv6</th>
            <td>{{ defaults(data.ipv6) }}</td>
          </tr>
        </tbody>
      </table>
      <h2>{{ t("netRoutes") }}</h2>
      <table class="q-table">
        <tbody>
          <tr
            v-for="(values, label) in {
              IPv4: data.ipv4,
              IPv6: data.ipv6,
              DNS: data.dns,
            }"
            :key="label"
          >
            <th>{{ label }}</th>
            <td>{{ list(values) }}</td>
          </tr>
        </tbody>
      </table>
    </template>
    <template v-if="admin && !error"><Listeners /></template>
  </section>
</template>
<style scoped>
h1 {
  font-size: 23px;
  margin: 0 0 var(--q-gap);
}
.network-view :deep(td) {
  vertical-align: top;
  white-space: pre-line;
}
.network-view :deep(h2) {
  font-size: 16px;
  margin: var(--q-gap) 0 8px;
}
.network-view :deep([role="alert"]) {
  color: var(--el-color-danger);
}
</style>
