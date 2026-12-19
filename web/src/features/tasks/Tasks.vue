<script setup lang="ts">
import SmartResults from "../disks/SmartResults.vue";
import SmartLast from "./SmartLast.vue";
import { computed, ref, watch } from "vue";
import ResourceList, {
  type ListCriteria,
} from "../../components/ResourceList.vue";
import { taskMessages } from "./messages";
import ImportTimer from "./ImportTimer.vue";
import History from "./History.vue";
import { useRoute } from "vue-router";
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import Editor from "./Editor.vue";
import Control from "./Control.vue";
import { useQueryClient, useQuery } from "@tanstack/vue-query";
import { ApiError, request } from "../../api";
import type { paths } from "../../openapi";
type Inventory =
  paths["/api/tasks"]["get"]["responses"][200]["content"]["application/json"]["data"];
type Task = Inventory["items"][number];
const props = defineProps<{ recent?: boolean }>();
const session = useQueryClient().getQueryData<{
  role: string;
  observation?: boolean;
}>(["session"]);
const admin = ref(
  !props.recent && session?.role === "admin" && !session.observation,
);
const route = props.recent ? undefined : useRoute();
const { t, te, locale } = useI18n();
const { data, isPending, isFetching, error, refetch } = useQuery({
  queryKey: ["tasks"],
  enabled: computed(() => typeof route?.query.timer !== "string"),
  retry: false,
  gcTime: 0,
  queryFn: async ({ signal }) => {
    const v = await request<Inventory>("tasks", { signal });
    if (
      !Array.isArray(v.items) ||
      !Array.isArray(v.upcoming) ||
      typeof v.partial !== "boolean" ||
      !Number.isSafeInteger(v.at) ||
      !["native", "mock"].includes(v.mode)
    )
      throw new Error();
    return v;
  },
  refetchInterval: ({ state }) => {
    const e = state.error;
    if (e instanceof ApiError && [401, 403].includes(e.status)) return false;
    const v = state.data;
    return Math.min(
      60000,
      Math.max(1000, (v?.upcoming[0]?.next ?? Infinity) - (v?.at ?? 0)),
    );
  },
});
const failure = computed(() => {
  const e = error.value;
  if (e instanceof ApiError) {
    if (e.status === 401) return "unauthorized";
    if (e.status === 403) return "forbidden";
    if (e.status === 0) return "offline";
    if (e.status === 404) return "not_found";
  }
  return "taskError";
});
const { t: copy } = useI18n({ messages: taskMessages });
const criteria = ref<ListCriteria>({});
watch(
  () => route?.query.page,
  (page) => {
    criteria.value = { ...criteria.value, page: Number(page) || 1 };
  },
  { immediate: true },
);
const filters = computed(() =>
  (["owner", "active", "boot"] as const).map((key) => ({
    key,
    label: t(
      { owner: "taskOwner", active: "taskActive", boot: "taskBoot" }[key],
    ),
    options: [...new Set(data.value?.items.map((row) => row[key]))].map(
      (value) => ({ value, label: label(value) }),
    ),
    matches: (row: Task, value: string) => row[key] === value,
  })),
);
function timestamp(row: Task) {
  return row.nextState === "known" &&
    row.next &&
    Number.isFinite(new Date(row.next).valueOf())
    ? row.next
    : Infinity;
}
const sorts = computed(() => [
  {
    key: "next",
    label: copy("byNext"),
    compare: (a: Task, b: Task) => timestamp(a) - timestamp(b),
  },
]);
const sources = computed(
  () => new Map(data.value?.items.map((item) => [item.name, item])),
);
function risk(name: string) {
  const old = sources.value.get(name);
  if (old?.active === "active" || old?.boot.startsWith("enabled"))
    return "importDuplicate";
  return old?.active === "inactive" && old.boot === "disabled"
    ? ""
    : "importUncertain";
}
function label(state: string) {
  if (state === "readFailed") return t("ioFailed");
  const key = "task_" + state;
  return te(key) ? t(key) : state;
}
function next(task: Task) {
  if (task.nextState === "known")
    return Number.isFinite(timestamp(task))
      ? new Date(timestamp(task)).toLocaleString(locale.value)
      : t("task_unknown");
  return label(task.nextState === "failed" ? "readFailed" : task.nextState);
}
</script>
<template>
  <History
    v-if="route && typeof route.query.timer === 'string'"
    :timer="route.query.timer"
    :key="route.query.timer"
  />
  <ImportTimer
    v-else-if="
      admin &&
      typeof route?.query.import === 'string' &&
      failure !== 'unauthorized' &&
      failure !== 'forbidden'
    "
    :key="route.query.import"
    :name="route.query.import"
    :items="error ? [] : (data?.items ?? [])"
  />
  <Control
    v-else-if="admin && typeof route?.query.control === 'string'"
    :key="route.query.control"
    :name="route.query.control"
  />
  <Editor
    v-else-if="admin && typeof route?.query.editor === 'string'"
    :key="route.query.editor"
    :name="route.query.editor"
  />
  <p
    v-else-if="
      !admin &&
      route &&
      ['editor', 'import', 'control'].some(
        (k) => typeof route?.query[k] === 'string',
      )
    "
    role="alert"
  >
    {{ t("forbidden") }}
  </p>
  <section v-else class="tasks">
    <div class="heading">
      <strong v-if="recent">{{ t("upcoming") }}</strong>
      <div v-else>
        <h1>{{ t("tasks") }}</h1>
        {{ copy("independent") }}
      </div>
      <RouterLink
        class="el-button el-button--primary"
        v-if="admin && !error && data?.mode === 'native'"
        :to="{ query: { editor: '' } }"
        >{{ t("newTask") }}</RouterLink
      >

      <RouterLink v-if="recent" to="/tasks">{{ t("allTasks") }}</RouterLink>
      <span v-if="data && !error">{{ t(data.mode) }}</span>
      <ElButton
        v-if="!recent || error"
        :loading="isFetching"
        @click="refetch()"
        >{{ t(error ? "retry" : "refresh") }}</ElButton
      >
    </div>
    <p v-if="isPending" role="status">{{ t("fetching") }}</p>
    <p v-else-if="error" role="alert">{{ t(failure) }}</p>
    <template v-else-if="data">
      <p v-if="data.partial" role="alert">{{ t("taskPartial") }}</p>
      <p v-if="!data.partial && !(recent ? data.upcoming : data.items).length">
        {{ t(recent ? "noUpcoming" : "noTasks") }}
      </p>
      <table v-if="recent && data.upcoming.length" class="q-table">
        <thead>
          <tr>
            <th>{{ t("taskName") }}</th>
            <th>{{ t("taskOwner") }}</th>
            <th>{{ t("taskNext") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="item in data.upcoming" :key="item.name">
            <td>{{ item.name }}</td>
            <td>
              {{ label(item.owner) }}
              <div v-if="item.source">
                {{ item.source }}
                <strong v-if="risk(item.source)" role="alert">{{
                  t(risk(item.source))
                }}</strong>
              </div>
            </td>
            <td>{{ next(item) }}</td>
          </tr>
        </tbody>
      </table>
      <ResourceList
        v-else-if="!recent && data.items.length"
        v-model:criteria="criteria"
        :rows="data.items"
        :page-size="50"
        :filters="filters"
        :sorts="sorts"
        :search-target="(row) => row.name"
        :search-text="(row) => [row.name, row.source, ...row.rules].join(' ')"
        :placeholder="copy('timerSearch')"
        v-slot="{ rows }"
      >
        <table class="q-table">
          <thead>
            <tr>
              <th>{{ t("taskName") }}</th>
              <th>{{ t("taskOwner") }}</th>
              <th>{{ t("taskNext") }}</th>
              <th>{{ t("taskActive") }}</th>
              <th>{{ t("taskBoot") }}</th>
              <th>{{ t("taskRules") }}</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="item in rows"
              :data-search-target="item.name"
              :key="item.name"
            >
              <td>
                <RouterLink
                  v-if="
                    admin && data.mode === 'native' && item.owner === 'managed'
                  "
                  :to="{ query: { editor: item.name } }"
                  >{{ item.name }}</RouterLink
                >
                <template v-else>{{ item.name }}</template>
                <div class="links">
                  <RouterLink
                    v-if="
                      admin &&
                      data.mode === 'native' &&
                      item.owner === 'external'
                    "
                    :to="{ query: { import: item.name } }"
                  >
                    {{ t("importTask") }}</RouterLink
                  >
                  <RouterLink
                    v-if="
                      admin &&
                      data.mode === 'native' &&
                      item.owner === 'managed'
                    "
                    :to="{ query: { control: item.name } }"
                  >
                    {{ t("taskControl") }}</RouterLink
                  >
                  <RouterLink
                    :to="{
                      query: {
                        page:
                          (criteria.page ?? 1) > 1 ? criteria.page : undefined,
                        timer: item.name,
                      },
                    }"
                    >{{ t("runHistory") }}</RouterLink
                  >
                </div>
              </td>
              <td>
                {{ label(item.owner) }}
                <div v-if="item.source">
                  {{ item.source }}
                  <strong role="alert" v-if="risk(item.source)">{{
                    t(risk(item.source))
                  }}</strong>
                </div>
              </td>
              <td>{{ next(item) }}</td>
              <td>
                {{ label(item.active)
                }}<SmartLast
                  v-if="
                    item.owner === 'managed' &&
                    item.name.startsWith('qishu-smart_')
                  "
                  :name="item.name"
                /><SmartResults
                  @denied="admin = false"
                  v-if="
                    admin &&
                    data.mode === 'native' &&
                    item.owner === 'managed' &&
                    item.name.startsWith('qishu-smart_')
                  "
                  :timer="item.name"
                />
              </td>
              <td>{{ label(item.boot) }}</td>
              <td>
                <div v-for="(rule, i) in item.rules" :key="i">{{ rule }}</div>
                <span v-if="item.schedule !== 'known'">{{
                  item.schedule === "failed"
                    ? t("ioFailed")
                    : label(item.schedule)
                }}</span>
              </td>
            </tr>
          </tbody>
        </table>
      </ResourceList>
    </template>
  </section>
</template>
<style scoped>
h1 {
  font-size: 23px;
  margin: 0 0 4px;
}
.links {
  display: flex;
  gap: 4px 12px;
  flex-wrap: wrap;
  margin-top: 4px;
}
.heading {
  display: flex;
  gap: 12px;
  align-items: center;
  flex-wrap: wrap;
  margin-bottom: var(--q-gap);
}
.heading > :first-child {
  margin-inline-end: auto;
}
a:not(.el-button) {
  color: var(--el-color-primary);
}
.el-button {
  text-decoration: none;
}
table {
  table-layout: fixed;
}
th:first-child {
  width: 23%;
}
th:nth-child(2),
th:nth-child(3) {
  width: 19%;
}
[role="alert"] {
  color: var(--el-color-danger);
}
</style>
