<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { useQuery } from "@tanstack/vue-query";
import { ElButton, ElDialog } from "element-plus";
import "element-plus/theme-chalk/el-dialog.css";
import { useI18n } from "vue-i18n";
import { request } from "../../api";
import { message, write } from "../auth/session";
import type { paths } from "../../openapi";
import RestoreSnapshot from "./RestoreSnapshot.vue";
const restore = ref<InstanceType<typeof RestoreSnapshot>>();
import CreateSnapshot from "./CreateSnapshot.vue";
import { useCapacity } from "./capacity";
type Route = paths["/api/zfs/snapshots"];
type Inventory =
  Route["get"]["responses"][200]["content"]["application/json"]["data"];
type Wake = Route["post"]["requestBody"]["content"]["application/json"];
const props = defineProps<{ admin: boolean }>();
const route = useRoute();
const { t, locale } = useI18n();
const capacity = useCapacity();
const dataset = computed(() =>
  typeof route.query.dataset === "string" ? route.query.dataset : "",
);
const pool = computed(() => dataset.value.split("/")[0]);
const pending = ref<Wake>();
const busy = ref(false),
  failure = ref("");
const extra = ref<Inventory["items"]>([]);
const consumed = ref<string[]>([]);
function checked(v: Inventory) {
  if (
    !["mock", "native"].includes(v.mode) ||
    typeof v.available !== "boolean" ||
    !Array.isArray(v.items) ||
    !Array.isArray(v.failed) ||
    !Array.isArray(v.skipped)
  )
    throw new Error();
  return v;
}
const { data, error, isFetching, refetch } = useQuery({
  queryKey: ["zfs/snapshots", () => props.admin],
  gcTime: 0,
  retry: false,
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
  queryFn: async ({ signal }) =>
    checked(await request<Inventory>("zfs/snapshots", { signal })),
});
const rows = computed(() =>
  [...(data.value?.items ?? []), ...extra.value].filter(
    (s) => !dataset.value || s.dataset === dataset.value,
  ),
);
const selected = ref<string[]>([]);
watch(rows, () => {
  selected.value = [];
});
function selectDelete(recursive = false) {
  const [first, ...additional] = selected.value;
  if (first) restore.value?.open("delete", first, additional, recursive);
}
const skipped = computed(
  () =>
    data.value?.skipped.filter(
      (p) =>
        (!pool.value || p.pool === pool.value) &&
        !consumed.value.includes(p.pool),
    ) ?? [],
);
const failed = computed(
  () => data.value?.failed.filter((p) => !pool.value || p === pool.value) ?? [],
);
let generation = 0;
watch([isFetching, () => props.admin], () => {
  generation++;
  pending.value = undefined;
  failure.value = "";
  extra.value = [];
  consumed.value = [];
});
watch(dataset, () => {
  pending.value = undefined;
});
function reason(e: unknown, fallback: string) {
  const key = message(e);
  return ["offline", "unauthorized", "forbidden", "not_found"].includes(key)
    ? key
    : fallback;
}
async function wake() {
  const body = pending.value;
  if (!props.admin || busy.value || !body) return;
  const current = generation;
  pending.value = undefined;
  busy.value = true;
  consumed.value.push(body.pool);
  try {
    const init = await write(body);
    if (current !== generation) return;
    const v = checked(await request<Inventory>("zfs/snapshots", init));
    if (!v.available || v.failed.length) throw new Error();
    if (current === generation) extra.value.push(...v.items);
  } catch (e) {
    if (current === generation) failure.value = reason(e, "snapshotRetry");
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <section :aria-busy="isFetching || busy">
    <ElButton :disabled="busy" :loading="isFetching" @click="refetch()">{{
      t("refresh")
    }}</ElButton>
    <ElButton v-if="dataset" @click="$router.push('/zfs/snapshots')">{{
      t("snapshotAll")
    }}</ElButton>
    <strong v-if="dataset"> {{ dataset }}</strong>
    <p v-if="isFetching || busy" role="status">{{ t("fetching") }}</p>
    <p v-if="error" role="alert">{{ t(reason(error, "snapshotError")) }}</p>
    <template v-else-if="data && !isFetching">
      <p v-if="data.mode === 'mock'">{{ t("mock") }}</p>
      <p v-if="!data.available" role="alert">{{ t("snapshotError") }}</p>
      <p v-if="failed.length" role="alert">
        {{ t("snapshotFailed", { names: failed.join(", ") }) }}
      </p>
      <p v-if="failure" role="alert">{{ t(failure) }}</p>
      <p v-for="p in skipped" :key="p.pool">
        {{ t("dsSkipped", { names: p.pool }) }}
        <ElButton
          v-if="admin && p.ticket"
          :disabled="busy"
          @click="pending = { pool: p.pool, ticket: p.ticket, allowWake: true }"
          >{{ t("snapshotWake", { pool: p.pool }) }}</ElButton
        >
      </p>
      <p
        v-if="
          data.available &&
          !busy &&
          !failure &&
          !rows.length &&
          !skipped.length &&
          !failed.length
        "
      >
        {{ t("snapshotEmpty") }}
      </p>
    </template>
    <RestoreSnapshot
      v-if="admin && !busy && !isFetching && (error || data?.mode === 'native')"
      ref="restore"
      :key="'restore:' + dataset"
      @refresh="refetch()"
    />
    <CreateSnapshot
      v-if="admin && !busy && !isFetching && (error || data?.mode === 'native')"
      :review-only="!!error || !data?.available"
      :key="dataset"
      :dataset="dataset"
      @refresh="refetch()"
    />
    <template v-if="!error && data && !isFetching">
      <template
        v-if="
          admin &&
          data.mode === 'native' &&
          data.available &&
          !busy &&
          selected.length
        "
      >
        <ElButton type="danger" plain @click="selectDelete()">{{
          t("sd_selected", { count: selected.length })
        }}</ElButton>
        <ElButton v-if="selected.length === 1" @click="selectDelete(true)">{{
          t("sd_recursive")
        }}</ElButton>
      </template>
      <div
        v-for="s in rows"
        :data-search-target="s.name"
        :key="s.name"
        class="snapshot-row"
      >
        <input
          v-if="admin && data.mode === 'native' && data.available && !busy"
          type="checkbox"
          v-model="selected"
          :value="s.name"
          :aria-label="t('sd_select', { name: s.name })"
          :disabled="
            !selected.includes(s.name) &&
            (selected.length >= 128 ||
              (!!selected.length &&
                selected[0]?.split(/[\/@]/)[0] !== s.name.split(/[\/@]/)[0]))
          "
        />
        <details>
          <summary>
            {{ s.name }} · {{ new Date(s.createdAt).toLocaleString(locale) }} ·
            {{ capacity(s.used) }}
          </summary>
          <dl>
            <dt>{{ t("datasets") }}</dt>
            <dd>{{ s.dataset }}</dd>
            <dt>{{ t("snapshotCreatedAt") }}</dt>
            <dd>{{ new Date(s.createdAt).toLocaleString(locale) }}</dd>
            <dt>{{ t("used") }}</dt>
            <dd>{{ t("dsBytes", { value: s.used }) }}</dd>
            <dt>{{ t("snapshotOrigin") }}</dt>
            <dd>
              {{ t("snapshot_" + s.origin) }} {{ s.schedule }}
              {{ s.scheduleId }}
            </dd>
          </dl>
          <template
            v-if="admin && data.mode === 'native' && data.available && !busy"
          >
            <ElButton @click="restore?.open('clone', s.name)">{{
              t("cloneSnapshot")
            }}</ElButton>
            <ElButton
              v-if="s.dataset.includes('/')"
              @click="restore?.open('rollback', s.name)"
              >{{ t("rollbackSnapshot") }}</ElButton
            >
          </template>
        </details>
      </div>
    </template>
    <ElDialog
      v-if="pending"
      :model-value="true"
      :title="t('snapshots')"
      width="440px"
      @close="pending = undefined"
    >
      {{ t("snapshotWarning", { pool: pending.pool }) }}
      <template #footer
        ><ElButton @click="pending = undefined">{{ t("cancel") }}</ElButton
        ><ElButton type="primary" @click="wake">{{
          t("snapshotWake", { pool: pending.pool })
        }}</ElButton></template
      >
    </ElDialog>
  </section>
</template>
<style scoped>
details {
  border-bottom: 1px solid var(--el-border-color);
  padding: 1rem 0;
  overflow-wrap: anywhere;
}
summary {
  cursor: pointer;
}
dl {
  display: grid;
  grid-template-columns: 10rem 1fr;
  gap: 0.6rem;
}
dd {
  margin: 0;
}

.snapshot-row {
  display: flex;
  align-items: baseline;
  gap: 0.5rem;
}
.snapshot-row details {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}
</style>
