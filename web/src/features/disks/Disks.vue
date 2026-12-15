<script setup lang="ts">
import ExpandPool from "./ExpandPool.vue";
import CreatePool from "./CreatePool.vue";
import Initialize from "./Initialize.vue";
import Check from "./Check.vue";
import Health from "./Health.vue";
import Mounts from "./Mounts.vue";
import { computed, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { useQuery } from "@tanstack/vue-query";
import { request, ApiError } from "../../api";
import type { paths } from "../../openapi";
type Inventory =
  paths["/api/disks"]["get"]["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ admin: boolean }>();
const route = useRoute();
const { t, locale } = useI18n();
const { data, error, isFetching, refetch } = useQuery({
  queryKey: ["disks", computed(() => props.admin)],
  retry: false,
  gcTime: 0,
  queryFn: async ({ signal }) => {
    const v = await request<Inventory>("disks", { signal });
    if (
      !Array.isArray(v.items) ||
      typeof v.partial !== "boolean" ||
      !["native", "mock"].includes(v.mode)
    )
      throw new Error();
    return v;
  },
});
const removed = ref<string[]>([]);
const unverified = ref<string[]>([]);
watch(data, (next, old) => {
  removed.value = [];
  unverified.value = [];
  if (!next || !old) return;
  const byName = new Map(next.items.map((d) => [d.name, d]));
  const fingerprints = new Set(next.items.map((d) => d.fingerprint));
  for (const previous of old.items) {
    if (previous.fingerprint && fingerprints.has(previous.fingerprint))
      continue;
    const current = byName.get(previous.name);
    if (!current) {
      (next.partial ? unverified : removed).value.push(previous.name);
    } else if (previous.fingerprint && current.fingerprint) {
      removed.value.push(previous.name);
    } else if (props.admin && (previous.identity || current.identity)) {
      unverified.value.push(previous.name);
    }
  }
});
const failure = computed(() => {
  const e = error.value;
  if (e instanceof ApiError) {
    if (e.status === 401) return "unauthorized";
    if (e.status === 403) return "forbidden";
    if (e.status === 404) return "not_found";
    if (e.status === 0) return "offline";
  }
  return "diskError";
});
const size = 50;
const pages = computed(() => Math.ceil((data.value?.items.length ?? 0) / size));
const page = computed(() =>
  Math.max(1, Math.min(pages.value, Math.floor(Number(route.query.page) || 1))),
);
const rows = computed(() =>
  data.value?.items.slice((page.value - 1) * size, page.value * size),
);
function capacity(n?: number) {
  if (n === undefined) return t("unknown");
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return (
    n.toLocaleString(locale.value, { maximumFractionDigits: 2 }) +
    " " +
    units[i]
  );
}
</script>
<template>
  <section :aria-busy="isFetching">
    <div class="tools">
      <ElButton :loading="isFetching" @click="refetch()">{{
        t("refresh")
      }}</ElButton>
      <span v-if="isFetching" role="status">{{ t("fetching") }}</span>
      <span v-else>{{ t("diskHint") }}</span>
    </div>
    <p v-if="error" role="alert">{{ t(failure) }}</p>
    <template v-else-if="data">
      <CreatePool
        v-if="admin && data.mode === 'native' && !data.partial"
        :items="data.items"
        :capacity="capacity"
        @refresh="refetch()"
      />
      <ExpandPool
        v-if="admin && data.mode === 'native' && !data.partial"
        :items="data.items"
        :capacity="capacity"
        @refresh="refetch()"
      />
      <p v-if="data.mode === 'mock'">{{ t("mock") }}</p>
      <p role="alert" v-if="data.partial">{{ t("diskPartial") }}</p>
      <p role="status" v-if="removed.length">
        {{ t("diskRemoved") }} · {{ removed.join(", ") }}
      </p>
      <p role="status" v-if="unverified.length">
        {{ t("diskUnverified") }} · {{ unverified.join(", ") }}
      </p>
      <p v-if="!data.partial && !data.items.length">{{ t("diskEmpty") }}</p>
      <details
        v-for="disk in rows"
        :data-search-target="disk.name"
        :key="disk.fingerprint || disk.name"
      >
        <summary>
          <span class="row"
            ><strong>{{ disk.name }}</strong
            ><span>{{ disk.model || t("unknown") }}</span
            ><span>{{ capacity(disk.capacity) }}</span
            ><span>{{
              t(disk.state === "unknown" ? "unknown" : "disk_" + disk.state)
            }}</span></span
          >
        </summary>
        <p v-if="admin && disk.identity">
          {{ t("diskIdentity") }} ·
          <code v-if="disk.fingerprint">{{ disk.fingerprint }}</code><strong
            v-else
            >{{ t("disk_" + disk.identity) }}</strong
          >
        </p>
        <p v-if="disk.health"><Health :health="disk.health" /></p>
        <Check
          v-if="
            admin &&
            data.mode === 'native' &&
            disk.fingerprint &&
            disk.identity === 'known' &&
            disk.state === 'online'
          "
          :key="disk.name + disk.fingerprint"
          :name="disk.name"
          :fingerprint="disk.fingerprint"
        />
        <table v-if="disk.nodes.length">
          <thead>
            <tr>
              <th>{{ t("diskDevice") }}</th>
              <th>{{ t("diskTargets") }}</th>
              <th>{{ t("diskMounts") }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="node in disk.nodes" :key="node.name">
              <td>{{ node.name }} · {{ t("disk_" + node.kind) }}</td>
              <td>
                {{
                  node.targets.join(", ") || (data.partial ? t("unknown") : "—")
                }}
              </td>
              <td>
                {{
                  node.mounts?.join(", ") ||
                  t(node.mounts ? "diskNoDirectMount" : "unknown")
                }}
              </td>
            </tr>
          </tbody>
        </table>
        <Initialize
          v-if="
            admin &&
            data.mode === 'native' &&
            !data.partial &&
            disk.state === 'online' &&
            disk.identity === 'known' &&
            disk.fingerprint &&
            disk.nodes.every(
              (n) => n.kind !== 'logical' && n.mounts?.length === 0,
            )
          "
          :key="disk.name + disk.fingerprint"
          :name="disk.name"
          :target="disk.fingerprint"
          @refresh="refetch()"
        />
      </details>
      <div class="tools" v-if="pages > 1">
        <RouterLink v-if="page > 1" :to="{ query: { page: page - 1 } }">{{
          t("taskPrevious")
        }}</RouterLink>
        {{ page }} / {{ pages }}
        <RouterLink v-if="page < pages" :to="{ query: { page: page + 1 } }">{{
          t("taskMore")
        }}</RouterLink>
      </div>
    </template>
    <Mounts v-if="admin && data?.mode === 'native' && !error" />
  </section>
</template>
<style scoped>
.tools {
  display: flex;
  align-items: center;
  gap: 16px;
  margin-block: 16px;
  color: var(--el-text-color-regular);
}
summary {
  cursor: pointer;
  padding: 14px 8px;
}
summary:hover {
  background: var(--el-fill-color-light);
}
summary:focus-visible {
  outline: 2px solid var(--el-color-primary);
}
.row {
  display: inline-grid;
  width: calc(100% - 28px);
  grid-template-columns: 1fr 2fr 1fr 1.4fr;
  gap: 12px;
}
details {
  border-bottom: 1px solid var(--el-border-color);
  overflow-wrap: anywhere;
}
details[open] {
  padding-bottom: 16px;
}
table {
  width: 100%;
  table-layout: fixed;
  border-collapse: collapse;
}
th,
td {
  text-align: left;
  padding: 8px;
}
th {
  background: var(--el-fill-color-light);
}
a {
  color: var(--el-color-primary);
}
</style>
