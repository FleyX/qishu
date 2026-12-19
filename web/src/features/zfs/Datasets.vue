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
import ResourceList from "../../components/ResourceList.vue";
import { storageMessages } from "./storageMessages";
type Row = Inventory["items"][number];
import { useCapacity } from "./capacity";
const capacity = useCapacity();
const { t: label } = useI18n({ messages: storageMessages });
const { t } = useI18n();
const props = defineProps<{ admin: boolean }>();
const deletion = ref<InstanceType<typeof DeleteDataset>>();
const selected = ref<{ name: string; grow: boolean }>();
watch(
  () => props.admin,
  () => {
    selected.value = undefined;
    expanded.clear();
    copyResult.value = undefined;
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
  // 会话身份变更时由 App 重建页面。事件流短暂断开只撤下管理权限，不应重新读盘。
  queryKey: ["zfs/datasets"],
  refetchOnWindowFocus: false,
  retry: false,
  networkMode: "always",
  refetchOnReconnect: false,
  gcTime: 0,
  queryFn: async ({ signal }) => {
    const v = await request<Inventory>("zfs/datasets", { signal });
    if (
      !Array.isArray(v.items) ||
      !Array.isArray(v.skipped) ||
      !Array.isArray(v.failed) ||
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

function compression(d: Row) {
  const p = d.properties.find((p) => p.name === "compression");
  return p
    ? effective(p) + " · " + t("dsOrigin." + p.source, { name: p.from })
    : t("unknown");
}
const filters = computed(() => [
  {
    key: "kind",
    label: label("type"),
    options: [
      { value: "filesystem", label: t("dsFilesystem") },
      { value: "volume", label: t("dsVolume") },
    ],
    matches: (row: Row, value: string) => row.kind === value,
  },
]);
const copyResult = ref<{ name: string; key: string }>();
async function copy(name: string) {
  try {
    await navigator.clipboard.writeText(name);
    copyResult.value = { name, key: "copied" };
  } catch {
    copyResult.value = { name, key: "manual" };
  }
}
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
      <p v-if="data.partial" role="alert">
        {{ t("dsPartial") }}
        <span v-if="data.failed?.length">{{
          t("dsFailed", { names: data.failed.join(", ") })
        }}</span>
      </p>
      <p v-if="data.skipped.length" role="status">
        {{ t("dsSkipped", { names: data.skipped.join(", ") }) }}
      </p>
      <ResourceList
        v-if="data.items.length"
        :rows="data.items"
        :search-target="(d) => d.name"
        :search-text="(d) => d.name + ' ' + compression(d)"
        :filters="filters"
        :placeholder="label('datasetSearch')"
        v-slot="{ rows }"
      >
        <div class="inventory">
          <div class="columns">
            <span>{{ t("datasets") }}</span><span>{{ label("type") }}</span
            ><span>{{ label("compression") }}</span
            ><span>{{ t("used") }}</span
            ><span>{{ t("available") }}</span
            ><span>{{ t("dsReferenced") }}</span>
          </div>
          <details
            v-for="d in rows"
            :data-search-target="d.name"
            :key="d.name"
            :open="expanded.has(d.name)"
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
                <span>{{ compression(d) }}</span><span>{{
                  capacity(d.used)
                }}</span>
                <span>{{ capacity(d.available) }}</span>
                <span>{{ capacity(d.referenced) }}</span>
              </span>
            </summary>
            <div class="actions">
              <ElButton @click="copy(d.name)">{{ label("copy") }}</ElButton>
              <span role="status" v-if="copyResult?.name === d.name">{{
                label(copyResult.key)
              }}</span>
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
                v-if="
                  props.admin && data.mode === 'native' && expanded.has(d.name)
                "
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
            </div>
            <table class="q-table" v-if="expanded.has(d.name)">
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
        </div></ResourceList
      >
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
<style scoped lang="scss">
@use "./storage";
.inventory {
  --layout: 2.3fr 1fr 1.6fr repeat(3, 1fr);
}
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  margin-top: 12px;
}
.actions :deep(.el-button) {
  margin-inline-start: 0;
}
.actions :deep(.editor) {
  padding: 0;
  max-width: 100%;
}
table {
  table-layout: fixed;
  margin-top: 14px;
}
strong,
td {
  user-select: all;
}
</style>
