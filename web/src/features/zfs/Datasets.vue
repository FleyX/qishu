<script setup lang="ts">
import { computed, reactive, ref, watch } from "vue";

import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { useQuery } from "@tanstack/vue-query";
import { request, ApiError } from "../../api";
import type { paths } from "../../openapi";
type Inventory =
  paths["/api/zfs/datasets"]["get"]["responses"][200]["content"]["application/json"]["data"];
import Encryption from "./Encryption.vue";
import DeleteDataset from "./DeleteDataset.vue";
import VolumeDialog from "./VolumeDialog.vue";
import Properties from "./Properties.vue";
import { useCapacity } from "./capacity";
const capacity = useCapacity();
const { t } = useI18n();
const props = defineProps<{ admin: boolean }>();
const deletion = ref<InstanceType<typeof DeleteDataset>>();
const selected = ref<{ name: string; grow: boolean }>();
watch(
  () => props.admin,
  () => {
    selected.value = undefined;
  },
);
const expanded = reactive(new Set<string>());
function toggle(name: string, event: Event) {
  if ((event.target as HTMLDetailsElement).open) expanded.add(name);
  else expanded.delete(name);
}
function effective(p: Inventory["items"][number]["properties"][number]) {
  if (!p.value) return t("unknown");
  if (p.name === "quota" && p.value === "0") return t("dsUnlimited");
  return [
    "quota",
    "reservation",
    "volsize",
    "volblocksize",
    "recordsize",
  ].includes(p.name)
    ? t("dsBytes", { value: p.value })
    : p.value;
}
const { data, error, isFetching, refetch } = useQuery({
  queryKey: ["zfs/datasets", () => props.admin],
  refetchOnWindowFocus: false,
  retry: false,
  gcTime: 0,
  queryFn: async ({ signal }) => {
    const v = await request<Inventory>("zfs/datasets", { signal });
    if (
      !Array.isArray(v.items) ||
      !Array.isArray(v.skipped) ||
      typeof v.partial !== "boolean" ||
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
  return "dsError";
});
</script>
<template>
  <section :aria-busy="isFetching">
    <DeleteDataset v-if="admin" ref="deletion" @refresh="refetch()" />
    <div class="tools">
      <ElButton :loading="isFetching" @click="refetch()">{{
        t("refresh")
      }}</ElButton>
      <span v-if="isFetching" role="status">{{ t("fetching") }}</span>
      <span v-else>{{ t("dsHint") }}</span>
    </div>
    <p v-if="error" role="alert">{{ t(failure) }}</p>
    <template v-else-if="data">
      <p v-if="data.mode === 'mock'">{{ t("mock") }}</p>
      <p v-if="!data.available" role="status">{{ t("poolMissing") }}</p>
      <p
        v-else-if="!data.items.length && !data.skipped.length && !data.partial"
      >
        {{ t("poolEmpty") }}
      </p>
      <p v-if="data.partial" role="alert">{{ t("dsPartial") }}</p>
      <p v-if="data.skipped.length" role="status">
        {{ t("dsSkipped", { names: data.skipped.join(", ") }) }}
      </p>
      <div class="tree">
        <details
          v-for="d in data.items"
          :data-search-target="d.name"
          :key="d.name"
          @toggle="toggle(d.name, $event)"
        >
          <summary>
            <span class="row">
              <strong
                :style="{
                  paddingInlineStart:
                    Math.min(8, d.name.split('/').length - 1) * 1.2 + 'rem',
                }"
                >{{ d.name }}</strong
              >
              <span>{{
                t(d.kind === "volume" ? "dsVolume" : "dsFilesystem")
              }}</span>
              <span>{{ t("used") }} {{ capacity(d.used) }}</span>
              <span>{{ t("available") }} {{ capacity(d.available) }}</span>
              <span>{{ t("dsReferenced") }} {{ capacity(d.referenced) }}</span>
            </span>
          </summary>
          <ElButton
            v-if="expanded.has(d.name)"
            @click="
              $router.push({
                path: '/zfs/snapshots',
                query: { dataset: d.name },
              })
            "
            >{{ t("snapshots") }}</ElButton
          >
          <Properties
            v-if="
              props.admin &&
              data.mode === 'native' &&
              d.kind === 'filesystem' &&
              expanded.has(d.name)
            "
            :name="d.name"
          />
          <ElButton
            v-if="props.admin && data.mode === 'native' && expanded.has(d.name)"
            @click="selected = { name: d.name, grow: d.kind === 'volume' }"
            >{{
              t(d.kind === "volume" ? "zvol_grow" : "zvol_create")
            }}</ElButton
          >
          <ElButton
            v-if="
              admin &&
              data.mode === 'native' &&
              expanded.has(d.name) &&
              d.name.includes('/')
            "
            type="danger"
            plain
            @click="deletion?.open(d.name)"
            >{{ t("deleteDataset") }}</ElButton
          >
          <table v-if="expanded.has(d.name)">
            <thead>
              <tr>
                <th>{{ t("dsProperty") }}</th>
                <th>{{ t("dsValue") }}</th>
                <th>{{ t("dsSource") }}</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="p in d.properties.filter(
                  (p) => props.admin || p.name !== 'mountpoint',
                )"
                :key="p.name"
              >
                <td>{{ p.name }}</td>
                <td>{{ effective(p) }}</td>
                <td>{{ t("dsOrigin." + p.source, { name: p.from }) }}</td>
              </tr>
            </tbody>
          </table>
        </details>
      </div>
    </template>
    <VolumeDialog
      v-if="selected && props.admin"
      v-bind="selected"
      @close="selected = undefined"
      @refresh="refetch()"
    />
    <Encryption v-if="admin && data?.mode === 'native'" @refresh="refetch()" />
  </section>
</template>
<style scoped>
.tools {
  display: flex;
  gap: 12px;
  align-items: center;
  margin-bottom: 16px;
}
.tree {
  max-height: 70vh;
  overflow: auto;
  padding: 3px;
}
details {
  border-bottom: 1px solid var(--el-border-color);
}
summary {
  cursor: pointer;
  padding: 14px 0;
}
.row {
  display: inline-grid;
  vertical-align: middle;
  width: calc(100% - 26px);
  grid-template-columns: minmax(0, 2fr) 0.8fr repeat(3, 1fr);
  gap: 8px;
  align-items: center;
  overflow-wrap: anywhere;
}
table {
  width: 100%;
  table-layout: fixed;
  text-align: left;
  overflow-wrap: anywhere;
  background: var(--el-fill-color-lighter);
}
td,
th {
  padding: 8px 14px;
}
</style>
