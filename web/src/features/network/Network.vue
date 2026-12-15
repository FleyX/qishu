<script setup lang="ts">
import { useI18n } from "vue-i18n";
import { ElDivider } from "element-plus";
import Listeners from "./Listeners.vue";
import { useNetwork, problem } from "./query";
defineProps<{ admin: boolean }>();
const { t, locale } = useI18n();
const { data, error, isPending } = useNetwork("/api/network");
const unknown = () => t("scan_unavailable");
function list(values?: string[]) {
  return values?.join("\n") || (values ? t("empty") : unknown());
}
function defaults(routes?: string[]) {
  return list(routes?.filter((line) => /^default(?:\s|$)/.test(line)));
}
function pair(values?: number[], unit = "") {
  return (
    values
      ?.map(
        (n) =>
          n.toLocaleString(locale.value, { maximumFractionDigits: 2 }) + unit,
      )
      .join(" / ") ?? unknown()
  );
}
</script>
<template>
  <section class="network-view">
    <p v-if="isPending" role="status">{{ t("loading") }}</p>
    <p v-else-if="error" role="alert">{{ t(problem(error, "netFailure")) }}</p>
    <template v-else-if="data">
      <p>{{ t("netHint") }}</p>
      <table v-if="data.interfaces.length">
        <thead>
          <tr>
            <th>{{ t("netLink") }}</th>
            <th>{{ t("netTopology") }}</th>
            <th>{{ t("netAddr") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="n in data.interfaces" :key="n.index">
            <td>
              <strong>{{ n.name }}</strong> · {{ n.state ?? unknown()
              }}<br />MAC {{ n.mac ?? unknown() }} · MTU {{ n.mtu ?? unknown()
              }}<br />{{ t("netSpeed") }}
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
      <p v-else>{{ t("empty") }}</p>
      <template v-if="data.interfaces.length">
        <h2>{{ t("netTraffic") }}</h2>
        <table>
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
            <tr v-for="n in data.interfaces" :key="n.index">
              <td>{{ n.name }}</td>
              <td>{{ pair(n.rates, " B/s") }}</td>
              <td>{{ pair(n.bytes, " B") }}</td>
              <td>{{ pair(n.errors) }}</td>
              <td>{{ pair(n.dropped) }}</td>
            </tr>
          </tbody>
        </table>
      </template>
      <h2>{{ t("netGateway") }}</h2>
      <table>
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
      <table>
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
    <template v-if="admin && !error"><ElDivider /><Listeners /></template>
  </section>
</template>
<style scoped>
.network-view :deep(table) {
  width: 100%;
  border-collapse: collapse;
  font-variant-numeric: tabular-nums;
}
.network-view :deep(th),
.network-view :deep(td) {
  padding: 10px;
  text-align: left;
  vertical-align: top;
  white-space: pre-line;
  overflow-wrap: anywhere;
  line-height: 1.6;
  border-bottom: 1px solid var(--el-border-color-lighter);
}
.network-view :deep(th) {
  color: var(--el-text-color-secondary);
}
.network-view :deep(h2) {
  font-size: 16px;
  margin: 24px 0 8px;
}
</style>
