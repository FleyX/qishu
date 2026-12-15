<script setup lang="ts">
import { computed } from "vue";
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
const admin =
  !props.recent &&
  useQueryClient().getQueryData<{ role: string }>(["session"])?.role ===
    "admin";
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
const size = 50;
const pages = computed(() => Math.ceil((data.value?.items.length ?? 0) / size));
const page = computed(() =>
  Math.max(
    1,
    Math.min(pages.value, Math.floor(Number(route?.query.page) || 1)),
  ),
);
const rows = computed(() =>
  props.recent
    ? data.value?.upcoming
    : data.value?.items.slice((page.value - 1) * size, page.value * size),
);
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
  return task.nextState === "known" && task.next
    ? new Date(task.next).toLocaleString(locale.value)
    : label(task.nextState === "failed" ? "readFailed" : task.nextState);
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
  <section v-else class="tasks">
    <div class="heading">
      <RouterLink
        v-if="admin && data?.mode === 'native'"
        :to="{ query: { editor: '' } }"
        >{{ t("newTask") }}</RouterLink
      >
      <strong>{{ t(recent ? "upcoming" : "tasks") }}</strong>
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
      <p v-if="!data.partial && !rows?.length">
        {{ t(recent ? "noUpcoming" : "noTasks") }}
      </p>
      <table v-if="rows?.length">
        <thead>
          <tr>
            <th>{{ t("taskName") }}</th>
            <th>{{ t("taskOwner") }}</th>
            <template v-if="!recent"
              ><th>{{ t("taskActive") }}</th>
              <th>{{ t("taskBoot") }}</th>
              <th>{{ t("taskRules") }}</th></template
            >
            <th>{{ t("taskNext") }}</th>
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
              <template v-if="route">
                <RouterLink
                  v-if="
                    admin && data.mode === 'native' && item.owner === 'external'
                  "
                  :to="{ query: { import: item.name } }"
                >
                  · {{ t("importTask") }}</RouterLink
                >
                <RouterLink
                  v-if="
                    admin && data.mode === 'native' && item.owner === 'managed'
                  "
                  :to="{ query: { control: item.name } }"
                >
                  · {{ t("taskControl") }}</RouterLink
                >
                ·
                <RouterLink
                  :to="{ query: { page: route.query.page, timer: item.name } }"
                  >{{ t("runHistory") }}</RouterLink
                ></template
              >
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
            <template v-if="!recent"
              ><td>{{ label(item.active) }}</td>
              <td>{{ label(item.boot) }}</td>
              <td>
                <div v-for="(rule, i) in item.rules" :key="i">{{ rule }}</div>
                <span v-if="item.schedule !== 'known'">{{
                  item.schedule === "failed"
                    ? t("ioFailed")
                    : label(item.schedule)
                }}</span>
              </td></template
            >
            <td>{{ next(item) }}</td>
          </tr>
        </tbody>
      </table>
      <div v-if="!recent && pages > 1" class="heading">
        <RouterLink v-if="page > 1" :to="{ query: { page: page - 1 } }">{{
          t("taskPrevious")
        }}</RouterLink>
        {{ page }} / {{ pages }}
        <RouterLink v-if="page < pages" :to="{ query: { page: page + 1 } }">{{
          t("taskMore")
        }}</RouterLink>
      </div>
    </template>
  </section>
</template>
<style scoped>
.tasks {
  margin-block: 16px;
}
.heading {
  display: flex;
  align-items: center;
  gap: 16px;
  margin-block: 10px;
}
a {
  color: var(--el-color-primary);
}
table {
  width: 100%;
  border-collapse: collapse;
  table-layout: fixed;
}
th,
td {
  text-align: left;
  padding: 8px;
  overflow-wrap: anywhere;
  border-bottom: 1px solid var(--el-border-color-lighter);
}
th {
  color: var(--el-text-color-regular);
}
th:first-child {
  width: 24%;
}
th:last-child {
  width: 21%;
}
</style>
