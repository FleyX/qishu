<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useQuery } from "@tanstack/vue-query";
import { ElButton, ElDialog, ElDrawer } from "element-plus";
import "element-plus/theme-chalk/el-dialog.css";
import "element-plus/theme-chalk/el-drawer.css";
import ResourceList, {
  type ListCriteria,
} from "../../components/ResourceList.vue";
import { protectionMessages } from "./protectionMessages";
import {
  customRange,
  inRange,
  readCriteria,
  snapshotQuery,
  origins,
  ranges,
} from "./snapshotCriteria";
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
const { t: label } = useI18n({ messages: protectionMessages });
const router = useRouter();
const criteria = ref(readCriteria(route.query));
const dataset = computed(() => criteria.value.filters?.dataset || "");
function update(next: ListCriteria) {
  if (next.filters && next.filters.range !== "custom") {
    next.filters = { ...next.filters };
    delete next.filters.from;
    delete next.filters.to;
  }
  criteria.value = next;
  void router.replace({ query: snapshotQuery(next) });
}
watch(
  () => route.query,
  (query) => {
    criteria.value = readCriteria(query);
  },
);
const pending = ref<Wake>();
const busy = ref(false),
  failure = ref("");
const extra = ref<Inventory["items"]>([]);
const wakeFailures = ref<string[]>([]);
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
type Snapshot = Inventory["items"][number];
const detail = ref<Snapshot>();
const rows = computed(() =>
  [...(data.value?.items ?? []), ...extra.value].sort(
    (a, b) => b.createdAt - a.createdAt || a.name.localeCompare(b.name),
  ),
);
const filters = computed(() => [
  {
    key: "dataset",
    label: label("dataset"),
    options: [
      ...new Set(
        [...rows.value.map((s) => s.dataset), dataset.value].filter(Boolean),
      ),
    ]
      .sort()
      .map((value) => ({ value, label: value })),
    matches: (s: Snapshot, v: string) => s.dataset === v,
  },
  {
    key: "range",
    label: t("snapshotCreatedAt"),
    options: ranges.map(([value, key]) => ({
      value,
      label: label(key),
    })),
    matches: (s: Snapshot, v: string) =>
      v === "custom" || inRange(s.createdAt, v),
  },
  {
    key: "origin",
    label: t("snapshotOrigin"),
    options: origins.map((value) => ({ value, label: t("snapshot_" + value) })),
    matches: (s: Snapshot, v: string) => s.origin === v,
  },
]);
const sorts = computed(() => [
  {
    key: "asc",
    label: label("oldest"),
    compare: (a: Snapshot, b: Snapshot) => a.createdAt - b.createdAt,
  },
  {
    key: "name",
    label: label("alphabet"),
    compare: (a: Snapshot, b: Snapshot) => a.name.localeCompare(b.name),
  },
  {
    key: "used",
    label: label("largest"),
    compare: (a: Snapshot, b: Snapshot) => b.used - a.used,
  },
]);
const canReview = computed(
  () =>
    props.admin &&
    !busy.value &&
    !isFetching.value &&
    (error.value
      ? !["unauthorized", "forbidden"].includes(message(error.value))
      : data.value?.mode === "native"),
);
const writable = computed(
  () =>
    props.admin &&
    data.value?.mode === "native" &&
    data.value.available &&
    !busy.value &&
    !error.value &&
    !isFetching.value,
);
const selected = ref<string[]>([]);
watch([rows, criteria, writable], () => {
  selected.value = [];
  detail.value = undefined;
});
function action(kind: "clone" | "rollback", name: string) {
  detail.value = undefined;
  if (writable.value) restore.value?.open(kind, name);
}
function selectDelete(recursive = false) {
  const [first, ...additional] = selected.value;
  if (first) restore.value?.open("delete", first, additional, recursive);
}
const skipped = computed(
  () =>
    data.value?.skipped.filter((p) => !consumed.value.includes(p.pool)) ?? [],
);
const failed = computed(() => data.value?.failed ?? []);
let generation = 0;
watch([isFetching, () => props.admin], () => {
  generation++;
  pending.value = undefined;
  failure.value = "";
  extra.value = [];
  consumed.value = [];
  wakeFailures.value = [];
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
    if (current === generation) {
      wakeFailures.value.push(body.pool);
      failure.value = reason(e, "snapshotRetry");
    }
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
    <strong v-if="dataset && !rows.length"> {{ dataset }}</strong>
    <p>{{ label("hint") }} {{ label("reference") }}</p>
    <p v-if="isFetching || busy" role="status">{{ t("fetching") }}</p>
    <p v-if="error" role="alert">{{ t(reason(error, "snapshotError")) }}</p>
    <template v-else-if="data && !isFetching">
      <p v-if="data.mode === 'mock'">{{ t("mock") }}</p>
      <p v-if="!data.available" role="alert">{{ t("snapshotError") }}</p>
      <p v-if="failed.length" role="alert">
        {{ t("snapshotFailed", { names: failed.join(", ") }) }}
      </p>
      <p v-if="failure" role="alert">
        {{ wakeFailures.join(", ") }} · {{ t(failure) }}
      </p>
      <p v-for="p in skipped" :key="p.pool">
        {{ t("dsSkipped", { names: p.pool }) }}
        <ElButton
          v-if="admin && p.ticket"
          :disabled="busy"
          @click="pending = { pool: p.pool, ticket: p.ticket, allowWake: true }"
          >{{ t("snapshotWake", { pool: p.pool }) }}</ElButton
        >
      </p>
      <ElButton v-if="dataset && !rows.length" @click="update({})">{{
        t("snapshotAll")
      }}</ElButton>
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
      v-if="canReview"
      ref="restore"
      :key="'restore:' + dataset"
      @refresh="refetch()"
    />
    <CreateSnapshot
      v-if="canReview"
      :review-only="!!error || !data?.available"
      :key="dataset"
      :dataset="dataset"
      @refresh="refetch()"
    />
    <ResourceList
      v-if="!error && data?.available && !isFetching && rows.length"
      :criteria="criteria"
      @update:criteria="update"
      :rows="rows"
      :search-target="(s) => s.name"
      :search-text="(s) => s.name"
      :placeholder="label('name')"
      :filters="filters"
      :matches="(s, f) => customRange(s.createdAt, f)"
      :sorts="sorts"
      :original-label="label('newest')"
    >
      <template #conditions="{ values, setFilter }">
        <template v-if="values.range === 'custom'">
          <label v-for="key in ['from', 'to']" :key="key"
            >{{ label(key) }}
            <input
              type="date"
              :value="values[key] || ''"
              @change="
                setFilter(key, ($event.target as HTMLInputElement).value)
              "
            />
          </label>
          <span
            role="alert"
            v-if="values.from && values.to && values.from > values.to"
            >{{ label("invalid") }}</span
          >
        </template>
      </template>
      <template #default="{ rows: visible }">
        <div v-if="writable">
          <span>{{ label("selection") }}</span>
          <ElButton
            v-if="selected.length"
            type="danger"
            plain
            @click="selectDelete()"
            >{{ t("sd_selected", { count: selected.length }) }}</ElButton
          >
          <ElButton v-if="selected.length === 1" @click="selectDelete(true)">{{
            t("sd_recursive")
          }}</ElButton>
        </div>
        <table class="q-table">
          <thead>
            <tr>
              <th>{{ t("goal_snapshot") }}</th>
              <th>{{ t("used") }}</th>
              <th>{{ t("snapshotOrigin") }}</th>
              <th>{{ t("snapshotCreatedAt") }}</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="s in visible"
              :key="s.name"
              :data-search-target="s.name"
              :class="{ selected: selected.includes(s.name) }"
            >
              <td>
                <div class="snapshot-row">
                  <input
                    v-if="writable"
                    type="checkbox"
                    v-model="selected"
                    :value="s.name"
                    :aria-label="t('sd_select', { name: s.name })"
                    :disabled="
                      !selected.includes(s.name) &&
                      (selected.length >= 128 ||
                        (!!selected.length &&
                          selected[0]?.split(/[\/@]/)[0] !==
                            s.name.split(/[\/@]/)[0]))
                    "
                  />

                  <button class="detail" @click="detail = s">
                    {{ s.name }}
                  </button>
                </div>
              </td>
              <td>{{ capacity(s.used) }}</td>
              <td>{{ t("snapshot_" + s.origin) }}</td>
              <td>{{ new Date(s.createdAt).toLocaleString(locale) }}</td>
            </tr>
          </tbody>
        </table>
      </template>
    </ResourceList>
    <ElDrawer
      v-if="detail"
      :model-value="true"
      :title="detail.name"
      size="480px"
      @closed="detail = undefined"
    >
      <dl>
        <dt>{{ t("datasets") }}</dt>
        <dd>{{ detail.dataset }}</dd>
        <dt>{{ t("snapshotCreatedAt") }}</dt>
        <dd>{{ new Date(detail.createdAt).toLocaleString(locale) }}</dd>
        <dt>{{ t("used") }}</dt>
        <dd>{{ t("dsBytes", { value: detail.used }) }}</dd>
        <dt>{{ t("snapshotOrigin") }}</dt>
        <dd>
          {{ t("snapshot_" + detail.origin) }} {{ detail.schedule }}
          {{ detail.scheduleId }}
        </dd>
      </dl>
      <template v-if="writable">
        <ElButton @click="action('clone', detail.name)">{{
          t("cloneSnapshot")
        }}</ElButton>
        <ElButton
          v-if="detail.dataset.includes('/')"
          @click="action('rollback', detail.name)"
          >{{ t("rollbackSnapshot") }}</ElButton
        >
      </template>
    </ElDrawer>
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
section {
  overflow-wrap: anywhere;
}
.resource-list :deep(.conditions select) {
  max-width: min(360px, 100%);
}
.resource-list {
  margin-top: var(--q-gap);
}
.detail {
  border: none;
  padding: 0;
  background: none;
  font: inherit;
  text-align: start;
  color: var(--el-color-primary);
  cursor: pointer;
  overflow-wrap: anywhere;
}
.selected {
  background: var(--q-soft);
}
th:first-child {
  width: 42%;
}
input[type="date"] {
  height: var(--el-component-size);
  color: var(--el-text-color-primary);
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color);
  border-radius: var(--el-border-radius-base);
  padding-inline: 10px;
  font: inherit;
}
[role="alert"] {
  color: var(--el-color-danger);
}
dl {
  display: grid;
  grid-template-columns: 10rem 1fr;
  gap: 0.6rem;
}
dd {
  margin: 0;
  overflow-wrap: anywhere;
}

.snapshot-row {
  display: flex;
  align-items: baseline;
  gap: 0.5rem;
}
</style>
