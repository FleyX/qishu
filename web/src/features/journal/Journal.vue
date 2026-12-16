<script setup lang="ts">
import { ref, reactive, watch, onUnmounted } from "vue";
import { useI18n } from "vue-i18n";
import { ElButton, ElInput } from "element-plus";
import "element-plus/theme-chalk/el-input.css";
import { ApiError, request } from "../../api";
import { write } from "../auth/session";
import type { paths } from "../../openapi";
type Post = paths["/api/journal"]["post"];
type Body = Post["requestBody"]["content"]["application/json"];
type Result = Post["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ admin: boolean }>();
const { t } = useI18n();
const draft = reactive({ text: "", service: "", level: "", from: "", to: "" });
const result = ref<Result>(),
  error = ref(""),
  busy = ref(false),
  following = ref(false),
  denied = ref(false),
  partialDownload = ref(false);
let controller: AbortController | undefined, timer: number | undefined;
function stop() {
  clearTimeout(timer);
  controller?.abort();
  following.value = false;
  busy.value = false;
}
function clear() {
  stop();
  result.value = undefined;
  error.value = "";
  partialDownload.value = false;
}
function revoke() {
  clear();
  denied.value = true;
  Object.assign(draft, { text: "", service: "", level: "", from: "", to: "" });
}
watch(draft, clear, { flush: "sync" });
watch(
  () => props.admin,
  (allowed) => {
    if (!allowed) revoke();
    else {
      denied.value = false;
      load();
    }
  },
  { immediate: true },
);
onUnmounted(stop);

// 筛选和正文只留在本页内存，避免进入 URL、查询缓存及浏览器历史。
async function load(download = false) {
  if (!props.admin || denied.value || busy.value) return;
  if (download && !window.confirm(t("journalWarning"))) return;
  clearTimeout(timer);
  if (download) {
    following.value = false;
    partialDownload.value = false;
  }
  busy.value = true;
  error.value = "";
  controller = new AbortController();
  const { signal } = controller;
  const { text, service, level, from, to } = draft;
  const body: Body = {
    text,
    service,
    level,
    since: from ? Date.parse(from) : 0,
    until: to ? Date.parse(to) + 999 : 0,
    export: download,
  };
  try {
    if (!Number.isSafeInteger(body.since) || !Number.isSafeInteger(body.until))
      throw new ApiError(400, "invalid_request");
    const init = await write(body);
    if (signal.aborted) return;
    const data = await request<Result>("journal", { ...init, signal });
    if (signal.aborted) return;
    if (
      !Array.isArray(data.entries) ||
      typeof data.truncated !== "boolean" ||
      data.entries.some((e) =>
        [e.message, e.at, e.level, e.source].some((v) => typeof v !== "string"),
      )
    )
      throw new Error();
    result.value = data;
    if (download) {
      partialDownload.value = data.truncated;
      const blob = new Blob(
        [data.entries.map((e) => JSON.stringify(e)).join("\n")],
        { type: "application/x-ndjson" },
      );
      const a = document.createElement("a");
      a.href = URL.createObjectURL(blob);
      a.download = data.truncated ? "journal-partial.jsonl" : "journal.jsonl";
      try {
        a.click();
      } finally {
        setTimeout(() => URL.revokeObjectURL(a.href), 0);
      }
    }
  } catch (e) {
    if (signal.aborted) return;
    if (e instanceof ApiError && [401, 403].includes(e.status)) {
      revoke();
      return;
    }
    following.value = false;
    result.value = undefined;
    const code = e instanceof ApiError ? e.code : "";
    error.value =
      code === "journal_unavailable"
        ? "journalUnavailable"
        : code === "invalid_request" || code === "offline"
          ? code
          : download
            ? "journalDownloadFailed"
            : "journalFailed";
  } finally {
    if (!signal.aborted) {
      busy.value = false;
      if (following.value) timer = window.setTimeout(() => load(), 2000);
    }
  }
}
function follow() {
  if (following.value) {
    stop();
    return;
  }
  following.value = true;
  load();
}
</script>
<template>
  <h1>{{ t("journal") }}</h1>
  <p v-if="!admin || denied" role="alert">{{ t("adminOnly") }}</p>
  <section v-else>
    <form class="q-panel" autocomplete="off" @submit.prevent="load()">
      <p class="sensitive">{{ t("journalHint") }}</p>
      <label
        >{{ t("journalText")
        }}<ElInput
          v-model="draft.text"
          maxlength="256"
          :aria-label="t('journalText')"
      /></label>
      <label
        >{{ t("journalUnit")
        }}<ElInput
          v-model="draft.service"
          maxlength="255"
          :aria-label="t('journalUnit')"
      /></label>
      <label
        >{{ t("journalLevel")
        }}<select v-model="draft.level">
          <option value="">{{ t("journalAll") }}</option>
          <option
            v-for="(name, n) in [
              'emerg',
              'alert',
              'crit',
              'err',
              'warning',
              'notice',
              'info',
              'debug',
            ]"
            :key="name"
            :value="String(n)"
          >
            {{ n }} · {{ name }}
          </option>
        </select></label
      >
      <label
        >{{ t("journalFrom")
        }}<input v-model="draft.from" type="datetime-local" step="1"
      /></label>
      <label
        >{{ t("journalTo")
        }}<input v-model="draft.to" type="datetime-local" step="1"
      /></label>
      <div>
        <ElButton type="primary" native-type="submit" :loading="busy">{{
          t("refresh")
        }}</ElButton>
        <ElButton :disabled="busy && !following" @click="follow">{{
          t(following ? "journalStop" : "journalFollow")
        }}</ElButton>
        <ElButton :disabled="busy" @click="load(true)">{{
          t("journalExport")
        }}</ElButton>
      </div>
    </form>
    <p v-if="busy" role="status">{{ t("journalLoading") }}</p>
    <p v-if="error" role="alert">{{ t(error) }}</p>
    <p v-if="partialDownload || result?.truncated" role="alert">
      {{ t(partialDownload ? "journalIncomplete" : "journalPartial") }}
    </p>
    <p
      v-if="result && !result.entries.length && !result.truncated"
      role="status"
    >
      {{ t("empty") }}
    </p>
    <table class="q-table" v-if="result?.entries.length">
      <thead>
        <tr>
          <th
            v-for="key in [
              'time',
              'journalSource',
              'journalLevel',
              'journalMessage',
            ]"
            :key="key"
          >
            {{ t(key) }}
          </th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="(entry, i) in result.entries" :key="i">
          <td>{{ entry.at }}</td>
          <td>{{ entry.source || t("journalUnknown") }}</td>
          <td :class="{ critical: ['0', '1', '2', '3'].includes(entry.level) }">
            {{ entry.level || t("journalUnknown") }}
          </td>
          <td>{{ entry.message }}</td>
        </tr>
      </tbody>
    </table>
  </section>
</template>
<style scoped>
h1 {
  font-size: 23px;
  margin: 0 0 var(--q-gap);
}
form {
  display: flex;
  flex-wrap: wrap;
  align-items: end;
  gap: 12px;
  margin-bottom: var(--q-gap);
}
.sensitive {
  flex-basis: 100%;
  margin: 0;
  color: var(--el-color-warning);
}
.critical,
[role="alert"] {
  font-weight: 600;
  color: var(--el-color-danger);
}
form div {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
}
form div .el-button {
  margin: 0;
}
label:nth-of-type(-n + 2) {
  flex: 1 1 230px;
  max-width: 420px;
}
select,
input {
  padding-inline: 10px;
  font: inherit;
  color-scheme: inherit;
}
label {
  display: grid;
  gap: 6px;
}
select,
input {
  height: var(--el-component-size);
  color: var(--el-text-color-regular);
  background: var(--el-fill-color-blank);
  border: 1px solid var(--el-border-color);
  border-radius: 4px;
}
table {
  width: 100%;
  table-layout: fixed;
  text-align: left;
}
th:first-child {
  width: 21%;
}
th:nth-child(2) {
  width: 19%;
}
th:nth-child(3) {
  width: 10%;
}
td {
  overflow-wrap: anywhere;
  vertical-align: top;
  white-space: pre-wrap;
}
td:last-child {
  font-family: monospace;
}
</style>
