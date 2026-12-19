<script setup lang="ts">
import EditSurface from "./components/EditSurface.vue";
import { computed, onUnmounted, ref } from "vue";
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "./api";
import { message, write } from "./features/auth/session";
import type { paths } from "./openapi";
import Signals from "./features/dashboard/Signals.vue";
import Summary from "./features/dashboard/Summary.vue";
import Overview from "./features/monitor/Overview.vue";
import Navigation from "./features/navigation/Navigation.vue";
import Tasks from "./features/tasks/Tasks.vue";

defineProps<{ disconnected?: boolean }>();
type API = paths["/api/dashboard"];
type Layout = API["post"]["requestBody"]["content"]["application/json"];
type Item = Layout["items"][number];
type Status =
  API["post"]["responses"][200]["content"]["application/json"]["data"];
const extras = {
  network: "networkStatus",
  disks: "disks",
  pools: "pools",
  arc: "widgetArc",
  protection: "protection",
  failures: "widgetFailures",
  operations: "operations",
  services: "widgetServices",
  inbox: "widgetInbox",
  pages: "widgetPages",
} as const;
const additions: Item[] = (Object.keys(extras) as (keyof typeof extras)[]).map(
  (id) => ({ id, width: "half", visibility: "hidden" }),
);
const client = useQueryClient();
const admin =
  client.getQueryData<{ role: string }>(["session"])?.role === "admin";
const primary: Item["id"][] = [
  "monitor",
  "pools",
  "disks",
  "protection",
  "tasks",
  ...(admin ? ["operations" as const] : []),
  "favorites",
];
const defaults: Item[] = [
  ...primary.map((id): Item => ({
    id,
    width: id === "monitor" ? "full" : "half",
    visibility: "shown",
  })),
  ...additions.filter((row) => !primary.includes(row.id)),
];
const labels = {
  ...extras,
  tasks: "upcoming",
  favorites: "favorites",
  monitor: "liveOverview",
};
const { t } = useI18n();
const username = client.getQueryData<{ username: string }>([
  "session",
])?.username;
const key = ["dashboard", username];
const lifetime = new AbortController();
onUnmounted(() => lifetime.abort());
function checkAccess(e: unknown) {
  if (!lifetime.signal.aborted && e instanceof ApiError && e.status === 401)
    client.setQueryData(["session"], null);
}
const { data, error, refetch, isFetching } = useQuery({
  queryKey: key,
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
  gcTime: 0,
  retry: false,
  networkMode: "always",
  queryFn: async ({ signal }) => {
    try {
      const layout = await request<Layout>("dashboard", { signal });
      if (!username || layout.username !== username)
        throw new ApiError(403, "forbidden");
      // 仅在内存中扩展旧布局，保存前不改变账户偏好。
      const rows =
        Array.isArray(layout.items) && layout.items.length === 3
          ? [...layout.items, ...additions]
          : layout.items;
      if (
        !Array.isArray(rows) ||
        (rows.length &&
          (rows.length !== defaults.length ||
            !defaults.every((d) =>
              rows.some(
                (r) =>
                  r.id === d.id &&
                  ["half", "full"].includes(r.width) &&
                  ["shown", "hidden"].includes(r.visibility),
              ),
            )))
      )
        throw new Error();
      return rows;
    } catch (e) {
      if (!signal.aborted) checkAccess(e);
      throw e;
    }
  },
});
const standard = computed(() => data.value?.length === 0);
const layout = computed(() => (standard.value ? defaults : data.value));
const visible = computed(() =>
  layout.value?.filter(
    (r) =>
      r.visibility === "shown" &&
      (!standard.value || !["pools", "disks", "protection"].includes(r.id)),
  ),
);
const draft = ref<Item[]>();
let useDefaults = false;
const busy = ref(false),
  failure = ref(""),
  drag = ref<number>();
function edit(rows?: Item[], reset = standard.value) {
  drag.value = undefined;
  useDefaults = reset;
  draft.value = rows?.map((r) => ({ ...r }));
  failure.value = "";
}
function move(from: number | undefined, to: number) {
  const rows = draft.value;
  if (!rows || busy.value || from === undefined || to < 0 || to >= rows.length)
    return;
  rows.splice(to, 0, ...rows.splice(from, 1));
  drag.value = undefined;
}
const choices = ["half", "full", "shown", "hidden"] as const;
function setOption(index: number | undefined, value: (typeof choices)[number]) {
  if (index === undefined || !draft.value || busy.value) return;
  const row = draft.value[index]!;
  if (value === "half" || value === "full") row.width = value;
  else row.visibility = value;
  drag.value = undefined;
}
async function retryLayout() {
  const result = await refetch();
  if (result.isSuccess) failure.value = "";
}
async function save() {
  if (!draft.value || !username || busy.value) return;
  busy.value = true;
  failure.value = "";
  const rows = draft.value;
  const body: Layout = {
    username,
    items:
      useDefaults &&
      rows.every(
        (r, i) =>
          r.id === defaults[i]?.id &&
          r.width === defaults[i]?.width &&
          r.visibility === defaults[i]?.visibility,
      )
        ? []
        : rows,
  };
  try {
    const init = await write(body);
    const result = await request<Status>("dashboard", {
      ...init,
      signal: lifetime.signal,
    });
    if (result?.status !== "ok") throw new Error();
    await client.cancelQueries({ queryKey: key });
    if (lifetime.signal.aborted) return;
    client.setQueryData(key, body.items);
    edit();
  } catch (e) {
    checkAccess(e);
    failure.value = message(e);
    if (e instanceof ApiError && e.status === 403) {
      failure.value = "forbidden";
      draft.value = undefined;
    }
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <div v-if="error || failure === 'forbidden'" role="alert">
    {{ t(error ? message(error) : failure) }}
    <ElButton :loading="isFetching" @click="retryLayout">{{
      t("retry")
    }}</ElButton>
  </div>
  <p v-else-if="!data" role="status">{{ t("fetching") }}</p>
  <template v-else>
    <div class="tools">
      <h1>{{ t("home") }}</h1>
      <ElButton @click="edit(layout)">{{ t("editLayout") }}</ElButton>
    </div>
    <EditSurface
      drawer
      v-if="draft"
      :title="t('editLayout')"
      :busy="busy"
      @cancel="edit()"
      ><div class="tools">
        <ElButton :disabled="busy" @click="edit(defaults, true)">{{
          t("resetLayout")
        }}</ElButton>
        <ElButton :disabled="busy" @click="edit()">{{ t("cancel") }}</ElButton>
        <ElButton type="primary" :loading="busy" @click="save">{{
          t("saveLayout")
        }}</ElButton>
      </div>
      <div class="editor">
        <p>{{ t("layoutHint") }}</p>
        <div
          v-for="(row, i) in draft"
          :key="row.id"
          class="widget"
          :draggable="!busy"
          role="group"
          :aria-label="t(labels[row.id])"
          @dragstart="
            drag = i;
            $event.dataTransfer?.setData('text/plain', row.id);
          "
          @dragend="drag = undefined"
          @dragover.prevent
          @drop.prevent="move(drag, i)"
        >
          <strong>{{ i + 1 }} · {{ t(labels[row.id]) }}</strong>
          <ElButton :disabled="busy || !i" @click="move(i, i - 1)">{{
            t("moveUp")
          }}</ElButton>
          <ElButton
            :disabled="busy || i === draft.length - 1"
            @click="move(i, i + 1)"
            >{{ t("moveDown") }}</ElButton
          >
          <ElButton
            v-for="option in choices"
            :key="option"
            :disabled="busy"
            :aria-pressed="row.width === option || row.visibility === option"
            @click="setOption(i, option)"
            >{{ t("widget_" + option) }}</ElButton
          >
        </div>
        <div class="targets">
          <span
            v-for="option in choices"
            :key="option"
            @dragover.prevent
            @drop.prevent="setOption(drag, option)"
            >{{ t("widget_" + option) }}</span
          >
        </div>
        <p v-if="failure" role="alert">
          {{ t(failure) }} {{ t("layoutUnconfirmed") }}
        </p>
      </div> </EditSurface
    ><Signals
      v-if="!standard && !disconnected"
      :protection="visible?.some((r) => r.id === 'protection')"
    />
    <p v-if="disconnected" role="alert">{{ t("streamLost") }}</p>
    <p v-if="!visible?.length">{{ t("layoutEmpty") }}</p>
    <div class="dashboard" :class="{ standard, admin }">
      <div
        v-for="row in visible"
        :key="row.id"
        :class="[row.width, { 'q-panel': row.id !== 'monitor' }]"
        :data-widget="row.id"
      >
        <Overview v-if="row.id === 'monitor' && standard" integrated>
          <template #alerts="{ sensors, live }">
            <Signals
              v-if="!disconnected"
              :sensors="sensors"
              :live="live"
              protection
            />
          </template>
          <template #capacity
            ><Summary
              data-widget="pools"
              class="q-panel"
              id="pools"
              title="pools"
          /></template>
          <template #storage>
            <Summary
              :disconnected="disconnected"
              data-widget="disks"
              class="q-panel"
              id="disks"
              title="disks"
            />
            <Summary
              data-widget="protection"
              class="q-panel"
              id="protection"
              title="protection"
            />
          </template>
        </Overview>
        <Overview v-else-if="row.id === 'monitor'" />
        <Tasks v-else-if="row.id === 'tasks'" recent />
        <Navigation v-else-if="row.id === 'favorites'" favorites />
        <p
          v-else-if="
            disconnected && ['operations', 'inbox', 'services'].includes(row.id)
          "
          role="alert"
        >
          {{ t(labels[row.id]) }} · {{ t("streamLost") }}
        </p>
        <Summary
          v-else
          :disconnected="disconnected"
          :id="row.id"
          :title="labels[row.id]"
        />
      </div>
    </div>
  </template>
</template>
<style scoped>
.tools,
.widget,
.targets {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  margin-bottom: 12px;
}
.editor {
  border-block: 1px solid var(--el-border-color);
  margin-bottom: 20px;
}
.widget {
  cursor: grab;
  padding: 8px;
  background: var(--el-fill-color-light);
}
.widget strong {
  margin-right: auto;
}
button[aria-pressed="true"] {
  border-color: var(--el-color-primary);
  font-weight: bold;
  background: var(--el-color-primary-light-9);
  color: var(--el-text-color-primary);
}
.targets {
  gap: 12px;
  position: sticky;
  bottom: 8px;
  background: var(--el-bg-color);
  padding: 6px 0;
}
.targets span {
  flex: 1;
  text-align: center;
  padding: 10px;
  border: 1px dashed var(--el-border-color-darker);
}
.targets span:hover,
.widget:hover {
  background: var(--el-color-primary-light-9);
}
.dashboard {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--q-gap);
}
.full {
  grid-column: span 2;
}
.dashboard > div {
  container-type: inline-size;
  overflow: auto;
}

h1 {
  font-size: 23px;
  margin: 0 auto 0 0;
}
.standard.admin {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}
.standard .full {
  grid-column: 1/-1;
}
.standard :deep(.tasks) {
  margin: 0;
}
.standard :deep(.tasks .heading) {
  margin-top: 0;
  flex-wrap: wrap;
}
.standard :deep(.tasks th) {
  width: auto;
}
.standard :deep(.tasks th:first-child) {
  width: 40%;
}
.standard :deep(.tasks td),
.standard :deep(.tasks th) {
  padding: 7px 4px;
  font-size: 13px;
}
</style>
