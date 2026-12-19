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
import ResourceList from "../../components/ResourceList.vue";
import { storageMessages } from "./storageMessages";
type Row = Inventory["items"][number];
import { useCapacity } from "./capacity";
const capacity = useCapacity();
const { t: label } = useI18n({ messages: storageMessages });
const { t } = useI18n();
const { data, error, isFetching, refetch } = useQuery({
  queryKey: ["zfs/pools"],
  retry: false,
  networkMode: "always",
  refetchOnReconnect: false,
  refetchOnWindowFocus: false,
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

function unallocated(p: Row) {
  if (
    p.capacity !== undefined &&
    p.allocated !== undefined &&
    p.capacity >= p.allocated
  )
    return p.capacity - p.allocated;
}
function topology(p: Row) {
  const groups = new Map<string, number>();
  for (const n of p.nodes) {
    if (!/^data\.\d+\.\d+$/.test(n.position)) continue;
    const kind = n.kind === "unknown" ? t("unknown") : n.kind;
    groups.set(kind, (groups.get(kind) ?? 0) + 1);
  }
  return (
    Array.from(groups, ([kind, count]) =>
      count > 1 ? kind + " × " + count : kind,
    ).join(" · ") || t("unknown")
  );
}
function search(p: Row) {
  return [p.name, ...p.nodes.flatMap((n) => [n.kind, n.position, n.disk])].join(
    " ",
  );
}
const filters = computed(() => [
  {
    key: "state",
    label: t("state"),
    options: Array.from(
      new Set(data.value?.items.map((p) => p.state)),
      (value) => ({ value, label: value }),
    ),
    matches: (row: Row, value: string) => row.state === value,
  },
]);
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
      <ResourceList
        v-if="data.items.length"
        :rows="data.items"
        :search-target="(p) => p.name"
        :search-text="search"
        :filters="filters"
        :placeholder="label('poolSearch')"
        v-slot="{ rows }"
      >
        <div>{{ label("scope") }}</div>
        <div class="inventory">
          <div class="columns">
            <span>{{ t("poolName") }} / {{ t("state") }}</span
            ><span>{{ label("topology") }}</span
            ><span>{{ t("poolUsage") }}</span
            ><span>{{ label("free") }}</span
            ><span>{{ label("scan") }}</span>
          </div>
          <details
            v-for="pool in rows"
            :data-search-target="pool.name"
            :key="pool.name"
          >
            <summary>
              <span class="row">
                <span
                  ><strong>{{ pool.name }}</strong
                  ><br /><span :class="{ warn: pool.state !== 'ONLINE' }">{{
                    pool.state
                  }}</span></span
                >
                <span>{{ topology(pool) }}</span>
                <span
                  >{{ capacity(pool.allocated) }} / {{ capacity(pool.capacity)
                  }}<progress
                    v-if="pool.capacity && unallocated(pool) !== undefined"
                    :max="pool.capacity"
                    :value="pool.allocated"
                    :aria-label="t('poolUsage')"
                /></span>
                <span>{{ capacity(unallocated(pool)) }}</span>
                <span v-if="pool.scan && pool.scan.state !== 'NONE'"
                  >{{ pool.scan.kind }} · {{ t("scan_" + pool.scan.state)
                  }}<small v-if="pool.scan.total"
                    >{{ capacity(pool.scan.examined) }} /
                    {{ capacity(pool.scan.total) }}</small
                  ></span
                >
                <span v-else>{{
                  pool.scan ? t("scrubNone") : t("unknown")
                }}</span>
              </span>
            </summary>
            <p v-if="!pool.nodes.length">{{ t("poolNoTree") }}</p>
            <div
              v-else
              class="tree"
              tabindex="0"
              role="region"
              :aria-label="pool.name"
            >
              <table class="q-table">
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
                        warn: !['ONLINE', 'AVAIL', 'INUSE'].includes(
                          node.state,
                        ),
                      }"
                    >
                      {{ node.state }}
                    </td>
                    <td>
                      {{
                        node.disk ??
                        (["disk", "missing", "unknown", "file"].includes(
                          node.kind,
                        )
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
            <Scrub
              v-if="pool.scan"
              :scan="pool.scan"
              :pool="pool.name"
              :admin="admin"
              @refresh="refetch()"
            />
            <Features
              v-if="admin && data.mode === 'native'"
              :name="pool.name"
            />
            <Replacement
              v-if="admin && data.mode === 'native'"
              :pool="pool"
              @refresh="refetch()"
            />
          </details></div
      ></ResourceList>
    </template>
    <Monitoring v-if="admin" />
    <Transfer
      v-if="admin && !error && data?.mode === 'native'"
      @refresh="refetch()"
    />
  </section>
</template>
<style scoped lang="scss">
@use "./storage";
.inventory {
  --layout: 1.1fr 1fr 1.4fr 1fr 1.3fr;
}
.tree {
  overflow: auto;
  max-height: 45vh;
  margin-top: 12px;
}
table {
  white-space: nowrap;
}
th {
  position: sticky;
  top: 0;
}
.warn {
  color: var(--el-color-danger);
  font-weight: 600;
}
</style>
