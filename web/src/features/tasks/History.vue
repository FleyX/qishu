<script setup lang="ts">
import ResourceList from "../../components/ResourceList.vue";
import { taskMessages } from "./messages";
import { computed, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useI18n } from "vue-i18n";
import { ElButton } from "element-plus";
import { request, ApiError } from "../../api";
import type { paths } from "../../openapi";
type History =
  paths["/api/tasks/history"]["get"]["responses"][200]["content"]["application/json"]["data"];
type Logs =
  paths["/api/tasks/logs"]["get"]["responses"][200]["content"]["application/json"]["data"];
const { timer } = defineProps<{ timer: string }>();
const route = useRoute();
const { t, locale } = useI18n();
const { t: copy } = useI18n({ messages: taskMessages });
const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
const admin =
  useQueryClient().getQueryData<{ role: string }>(["session"])?.role ===
  "admin";
const id = computed(() =>
  typeof route.query.id === "string" ? route.query.id : "",
);
const outputTitle = ref<HTMLElement>();
const selected = ref<HTMLElement>();
watch(
  id,
  (value) => {
    (value ? outputTitle.value : selected.value)?.focus();
  },
  { flush: "post" },
);
const path = new URLSearchParams({ timer }).toString();
function denied(e: unknown) {
  return e instanceof ApiError && [401, 403, 404].includes(e.status);
}
const history = useQuery({
  queryKey: ["taskHistory", timer],
  retry: false,
  gcTime: 0,
  queryFn: ({ signal }) =>
    request<History>("tasks/history?" + path, { signal }),
  refetchInterval: (q) => (denied(q.state.error) ? false : 5000),
});
const { data, error, isPending } = history;
const logs = useQuery({
  queryKey: ["taskLogs", timer, id],
  retry: false,
  gcTime: 0,
  networkMode: "always",
  enabled: computed(() => admin && !!id.value && !denied(error.value)),
  queryFn: ({ signal }) =>
    request<Logs>(
      "tasks/logs?" + path + "&id=" + encodeURIComponent(id.value),
      { signal },
    ),
  refetchInterval: (q) => (denied(q.state.error) ? false : 1500),
});
const { data: output, error: logError } = logs;
function reason(e: unknown, fallback: string) {
  if (e instanceof ApiError) {
    if (e.status === 401) return "unauthorized";
    if (e.status === 403) return "forbidden";
    if (e.status === 404) return "not_found";
    if (e.status === 0 && fallback === "taskError") return "offline";
  }
  return fallback;
}
function outputText(text: string) {
  if (text === "[REDACTED]") return t("logHidden");
  if (
    [
      "snapshot_verified",
      "cleanup_verified",
      "cleanup_window",
      "cleanup_unknown",
    ].includes(text)
  )
    return t("retention_" + text);
  if (text === "timeout") return t("attemptTimedOut");
  const match = /^(attempt|exit) (\d+)$/.exec(text);
  if (match)
    return t(match[1] === "attempt" ? "attemptNumber" : "attemptExit", {
      value: match[2],
    });
  return text;
}
type Run = History["items"][number];
function result(state: Run["result"]) {
  return t(state === "stopped" ? "runStopped" : state);
}
const filters = computed(() => [
  {
    key: "result",
    label: t("result"),
    options: (["success", "failed", "unknown", "stopped"] as const).map(
      (value) => ({ value, label: result(value) }),
    ),
    matches: (row: Run, value: string) => row.result === value,
  },
]);
function search(row: Run) {
  return [
    date(row.start),
    date(row.end),
    result(row.result),
    row.exit,
    admin ? row.id : "",
  ].join(" ");
}
function date(ms?: number) {
  return ms && Number.isFinite(new Date(ms).valueOf())
    ? new Date(ms).toLocaleString(locale.value)
    : "—";
}
</script>
<template>
  <section>
    <RouterLink :to="{ query: { page: route.query.page } }">{{
      t("allTasks")
    }}</RouterLink>
    <h3>{{ timer }} · {{ t("runHistory") }}</h3>
    <p v-if="id && !admin" role="alert">{{ t("forbidden") }}</p>
    <p>{{ copy("localTime", { zone }) }}</p>
    <section class="q-panel" v-if="id && admin && !denied(error)">
      <h2 ref="outputTitle" tabindex="-1">{{ t("runLogs") }} · {{ id }}</h2>
      <RouterLink :to="{ query: { ...route.query, id: undefined } }">{{
        t("hideLogs")
      }}</RouterLink>

      <p>{{ t("logScope") }}</p>
      <p v-if="logError" role="alert">
        {{ t(reason(logError, "logInterrupted")) }}
        <ElButton @click="logs.refetch()">{{ t("retry") }}</ElButton>
      </p>
      <p v-else-if="!output" role="status">{{ t("fetching") }}</p>
      <p v-else-if="output.state !== 'available'">
        {{ t(output.state === "expired" ? "logExpired" : "logMissing") }}
      </p>
      <pre
        v-else
        tabindex="0"
      ><span v-for="(line,i) in output.lines" :key="i">{{date(line.at)}}  {{outputText(line.text)}}&#10;</span></pre>
    </section>
    <p v-if="isPending" role="status">{{ t("fetching") }}</p>
    <p v-else-if="error" role="alert">
      {{ t(reason(error, "taskError")) }}
      <ElButton @click="history.refetch()">{{ t("retry") }}</ElButton>
    </p>
    <template v-else-if="data">
      <p v-if="data.partial" role="alert">{{ t("taskPartial") }}</p>
      <p v-if="!data.partial && !data.items.length">{{ t("noRuns") }}</p>
      <template v-if="data.items.length">
        <p>{{ t("runEvidence") }}</p>
        <p v-if="data.items[0]">
          <strong>{{ copy("latestRun") }}</strong> ·
          {{ date(data.items[0].start) }} ·
          <strong :class="data.items[0].result">{{
            result(data.items[0].result)
          }}</strong>
        </p>
        <ResourceList
          :rows="data.items"
          :filters="filters"
          :search-text="search"
          :placeholder="copy('historySearch')"
          v-slot="{ rows }"
        >
          <table class="q-table">
            <thead>
              <tr>
                <th>{{ t("runStart") }}</th>
                <th>{{ t("runEnd") }}</th>
                <th>{{ t("runDuration") }}</th>
                <th>{{ t("result") }}</th>
                <th>{{ t("runExit") }}</th>
                <th v-if="admin">{{ t("runLogs") }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in rows" :key="row.id">
                <td>{{ date(row.start) }}</td>
                <td>{{ date(row.end) }}</td>
                <td>
                  {{
                    row.start && row.end && row.end >= row.start
                      ? row.end - row.start
                      : "—"
                  }}
                </td>
                <td :class="row.result">
                  {{ result(row.result) }}
                </td>
                <td>{{ row.exit ?? "—" }}</td>
                <td v-if="admin">
                  <RouterLink
                    :to="{ query: { ...route.query, id: row.id } }"
                    :aria-current="id === row.id ? 'true' : undefined"
                    @click="selected = $event.currentTarget as HTMLElement"
                    >{{ row.id }}</RouterLink
                  >
                </td>
              </tr>
            </tbody>
          </table></ResourceList
        >
      </template>
    </template>
  </section>
</template>
<style scoped>
table {
  table-layout: fixed;
}
.success {
  color: var(--el-color-success);
}
.failed,
[role="alert"] {
  color: var(--el-color-danger);
}
.unknown {
  color: var(--el-color-warning);
}
[aria-current] {
  font-weight: bold;
}
pre {
  overflow: auto;
  max-height: 32vh;
  background: var(--el-fill-color-light);
  padding: 12px;
  line-height: 1.65;
}
a {
  color: var(--el-color-primary);
}
h3,
h2 {
  overflow-wrap: anywhere;
}
</style>
