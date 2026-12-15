<script setup lang="ts">
import { computed } from "vue";
import Features from "./Features.vue";
import Transfer from "./Transfer.vue";
import Monitoring from "./Monitoring.vue";
import Scrub from "./Scrub.vue";
import Replacement from "./Replacement.vue";
defineProps<{ admin?: boolean }>();

import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { useQuery } from "@tanstack/vue-query";
import { request, ApiError } from "../../api";
import type { paths } from "../../openapi";
type Inventory =
  paths["/api/zfs/pools"]["get"]["responses"][200]["content"]["application/json"]["data"];
import { useCapacity } from "./capacity";
const capacity = useCapacity();
const { t } = useI18n();
const { data, error, isFetching, refetch } = useQuery({
  queryKey: ["zfs/pools"],
  retry: false,
  gcTime: 0,
  queryFn: async ({ signal }) => {
    const v = await request<Inventory>("zfs/pools", { signal });
    if (
      !Array.isArray(v.items) ||
      typeof v.available !== "boolean" ||
      !["native", "mock"].includes(v.mode)
    )
      throw new Error();
    return v;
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
  return "poolError";
});
</script>
<template>
  <section :aria-busy="isFetching">
    <div class="tools">
      <ElButton :loading="isFetching" @click="refetch()">{{
        t("refresh")
      }}</ElButton>
      <span v-if="isFetching" role="status">{{ t("fetching") }}</span>
      <span v-else>{{ t("poolHint") }}</span>
    </div>
    <p v-if="error" role="alert">{{ t(failure) }}</p>
    <template v-else-if="data">
      <p v-if="data.mode === 'mock'">{{ t("mock") }}</p>
      <p v-if="!data.available" role="status">{{ t("poolMissing") }}</p>
      <p v-else-if="!data.items.length">{{ t("poolEmpty") }}</p>
      <details
        v-for="pool in data.items"
        :data-search-target="pool.name"
        :key="pool.name"
      >
        <summary>
          <strong>{{ pool.name }}</strong> · {{ pool.state }} ·
          {{ t("poolUsage") }} {{ capacity(pool.allocated) }} /
          {{ capacity(pool.capacity) }}
        </summary>
        <Scrub
          v-if="pool.scan"
          :scan="pool.scan"
          :pool="pool.name"
          :admin="admin"
          @refresh="refetch()"
        />
        <Features v-if="admin && data.mode === 'native'" :name="pool.name" />
        <Replacement
          v-if="admin && data.mode === 'native'"
          :pool="pool"
          @refresh="refetch()"
        />
        <p v-if="!pool.nodes.length">{{ t("poolNoTree") }}</p>
        <div
          v-else
          class="tree"
          tabindex="0"
          role="region"
          :aria-label="pool.name"
        >
          <table>
            <thead>
              <tr>
                <th>{{ t("poolPosition") }}</th>
                <th>VDEV</th>
                <th>{{ t("state") }}</th>
                <th>{{ t("disks") }}</th>
                <th>{{ t("poolRead") }}</th>
                <th>{{ t("poolWrite") }}</th>
                <th>{{ t("poolChecksum") }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="node in pool.nodes" :key="node.position">
                <td>{{ node.position }}</td>
                <td
                  :style="{
                    paddingInlineStart:
                      (node.position.split('.').length - 2) * 1.25 +
                      0.75 +
                      'rem',
                  }"
                >
                  {{ node.kind === "unknown" ? t("unknown") : node.kind }}
                </td>
                <td
                  :class="{
                    warn: !['ONLINE', 'AVAIL', 'INUSE'].includes(node.state),
                  }"
                >
                  {{ node.state }}
                </td>
                <td>
                  {{
                    node.disk ??
                    (["disk", "missing", "unknown", "file"].includes(node.kind)
                      ? t("poolUnlinked")
                      : "—")
                  }}
                </td>
                <td
                  v-for="key in ['read', 'write', 'checksum'] as const"
                  :key="key"
                  :class="{ warn: node[key] }"
                >
                  {{ node[key] ?? t("unknown") }}
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </details>
    </template>
    <Monitoring v-if="admin" />
    <Transfer
      v-if="admin && !error && data?.mode === 'native'"
      @refresh="refetch()"
    />
  </section>
</template>
<style scoped>
.tools {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 16px;
}
summary {
  cursor: pointer;
  padding: 14px 0;
  overflow-wrap: anywhere;
}
details,
td {
  border-bottom: 1px solid var(--el-border-color);
}
.tree {
  overflow: auto;
  max-height: 60vh;
}
table {
  width: 100%;
  border-collapse: collapse;
  text-align: left;
  white-space: nowrap;
}
th,
td {
  padding: 10px 12px;
}
th {
  position: sticky;
  top: 0;
  background: var(--el-bg-color);
}
.warn {
  color: var(--el-color-danger);
  font-weight: 600;
}
</style>
