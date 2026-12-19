<script setup lang="ts">
import { reactive, ref, watch } from "vue";
import { ElButton, ElInput, ElCheckbox } from "element-plus";
import "element-plus/theme-chalk/el-input.css";
import "element-plus/theme-chalk/el-checkbox.css";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import { write, message } from "../auth/session";

import ReplicationCredential from "./ReplicationCredential.vue";
import { protectionMessages } from "./protectionMessages";

import type { paths } from "../../openapi";
type Endpoint = paths["/api/tasks/editor"]["post"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
const { t: label } = useI18n({ messages: protectionMessages });
const props = defineProps<{
  task?: NonNullable<Result["replicaTasks"]>[number];
  credentials?: boolean;
}>();
defineExpose({ isBusy: () => busy.value });
const emit = defineEmits<{ saved: [key: string]; denied: [] }>();
const { t } = useI18n();
const form = reactive({
  direction: props.credentials ? "push" : "",
  peer: "",
  source: "",
  target: "",
  recursive: false,
  window: "",
  calendar: "",
  success: "",
});
if (props.task) {
  const {
    source,
    target,
    calendar,
    window,
    success,
    recursive,
    direction,
    peer,
  } = props.task;
  Object.assign(form, {
    source,
    target,
    calendar,
    window,
    success,
    recursive,
    direction: direction ?? "",
    peer: peer ?? "",
  });
}
watch(
  () => form.direction,
  () => {
    form.peer = "";
    if (props.credentials) form.target = "";
  },
);
const busy = ref(false),
  result = ref<Result>(),
  failure = ref(""),
  notice = ref(""),
  password = ref(""),
  confirmName = ref("");
function cancel() {
  failure.value = "";
  result.value = undefined;
  password.value = confirmName.value = notice.value = "";
}
watch(form, cancel, { flush: "sync" });
async function submit(kind: "preview" | "review" | "confirm") {
  if (busy.value || props.credentials || (props.task && !form.calendar)) return;
  const confirmed = kind === "confirm";
  const revision = result.value?.draft.revision ?? "";
  if (confirmed && !revision) return;
  const { calendar, success, direction, peer, ...datasets } = form;
  const replication = direction ? { ...datasets, direction, peer } : datasets;
  const body = {
    action: confirmed
      ? calendar
        ? "scheduleReplication"
        : "runReplication"
      : kind === "preview"
        ? "previewReplication"
        : "reviewReplication",
    version: props.task?.version,
    replication,
    confirmed,
    draft: {
      name: "",
      user: "",
      script: "",
      reference: "",
      boot: 0,
      persistent: false,
      revision: confirmed ? revision : "",
      calendar,
      success,
    },
    ...(confirmed && calendar
      ? { password: password.value, confirmName: confirmName.value }
      : {}),
  };
  cancel();
  busy.value = true;
  try {
    const out = await request<Result>("tasks/editor", await write(body));
    if (confirmed && out.code !== "ok") {
      notice.value = "editor_unknown";
      return;
    }
    if (kind === "review")
      failure.value = out.replicaFailure
        ? t("repFailed", { at: new Date(out.replicaFailure).toLocaleString() })
        : t("repNoFailure");
    if (out.replicaBlocked) notice.value = "repConflict";
    else if (confirmed)
      emit(
        "saved",
        props.task ? "repUpdated" : calendar ? "repSaved" : "repQueued",
      );
    else if (!out.replication?.length) notice.value = "repEmpty";
    else result.value = out;
  } catch (e) {
    if (
      e instanceof ApiError &&
      (e.status === 403 ||
        (e.status === 401 && e.code !== "invalid_credentials"))
    )
      emit("denied");
    if (
      confirmed &&
      e instanceof ApiError &&
      (!e.status ||
        e.status === 408 ||
        e.code === "invalid_response" ||
        (e.status >= 500 && !e.code.startsWith("editor_")))
    ) {
      notice.value = "editor_unknown";
      return;
    }
    notice.value =
      e instanceof ApiError && e.code === "editor_conflict"
        ? "repConflict"
        : e instanceof ApiError && e.code.startsWith("editor_")
          ? e.code
          : message(e);
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <section class="replica">
    <template v-if="!credentials">
      <p v-if="task">{{ task.timer }} · {{ t("repFixed") }}</p>
      <p v-else>{{ t("repHelp") }}</p>
      <div class="fields">
        <label
          v-for="field in [
            'source',
            'target',
            'calendar',
            'window',
            'success',
          ] as const"
          :key="field"
          >{{
            t(
              task && field === "calendar" ? "repEditCalendar" : "rep_" + field,
            )
          }}<ElInput
            v-model="form[field]"
            :disabled="
              busy ||
              !!result ||
              (!!task && (field === 'source' || field === 'target'))
            "
        /></label>
        <ElCheckbox
          v-model="form.recursive"
          :disabled="busy || !!result || !!task"
          >{{ t("sc_recursive") }}</ElCheckbox
        >
      </div>
    </template>
    <label
      >{{ t("repDirection") }}
      <select v-model="form.direction" :disabled="busy || !!result || !!task">
        <option v-if="!credentials" value="">{{ t("repLocal") }}</option>
        <option value="push">{{ t("repPush") }}</option>
        <option value="pull">{{ t("repPull") }}</option>
      </select>
    </label>
    <label v-if="form.direction"
      >{{ t("repPeer") }}
      <ElInput v-model="form.peer" :disabled="busy || !!result || !!task" />
    </label>
    <p v-if="form.direction">{{ t("repSSH") }} {{ label("credential") }}</p>
    <template v-if="credentials">
      <label
        >{{ t(form.direction === "push" ? "rep_target" : "rep_source")
        }}<ElInput v-model="form.target" :disabled="busy"
      /></label>
      <ReplicationCredential
        :key="JSON.stringify([form.direction, form.peer, form.target])"
        v-model:busy="busy"
        :direction="form.direction"
        :name="form.peer"
        :dataset="form.target"
        @denied="emit('denied')"
      />
    </template>
    <template v-else>
      <p v-if="busy" role="status">{{ t("repBusy") }}</p>
      <p v-if="failure" role="alert">{{ failure }}</p>
      <p v-if="notice" role="status">{{ t(notice) }}</p>
      <template v-if="result">
        <p v-if="result.times?.length">
          {{ result.zone }} · {{ result.times.join(" · ") }}
        </p>
        <table class="q-table">
          <thead>
            <tr>
              <th
                v-for="key in ['source', 'target', 'baseline', 'mode']"
                :key="key"
              >
                {{ t("rep_" + key) }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in result.replication" :key="item.source">
              <td>
                {{ item.source }}@{{ item.point }}<br />GUID {{ item.guid }}
              </td>
              <td>{{ item.target }}</td>
              <td>{{ item.baseline || "—" }}</td>
              <td>{{ t("rep_" + item.mode) }}</td>
            </tr>
          </tbody>
        </table>
        <div v-if="result.draft.revision && form.calendar" class="fields">
          <label>{{ t("repName") }}<ElInput v-model="confirmName" /></label>
          <label
            >{{ t("password")
            }}<ElInput
              type="password"
              v-model="password"
              autocomplete="current-password"
          /></label>
        </div>
        <ElButton @click="cancel">{{ t("cancel") }}</ElButton>
        <ElButton
          v-if="result.draft.revision"
          type="primary"
          @click="submit('confirm')"
          >{{
            t(task ? "repUpdate" : form.calendar ? "repSchedule" : "repRun")
          }}</ElButton
        >
      </template>
      <template v-else>
        <ElButton
          :disabled="busy || (!!task && !form.calendar)"
          @click="submit('review')"
          >{{ t("repReview") }}</ElButton
        >
        <ElButton
          type="primary"
          :disabled="busy || (!!task && !form.calendar)"
          @click="submit('preview')"
          >{{ t("repPreview") }}</ElButton
        >
      </template>
    </template>
  </section>
</template>
<style scoped>
.replica {
  overflow-wrap: anywhere;
}
.fields {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 1rem;
  margin: 1rem 0;
  align-items: end;
}
select {
  color: var(--el-text-color-primary);
  background: var(--el-bg-color);
  padding: 0.4rem;
  margin: 0.5rem;
}
table {
  margin: var(--q-gap) 0;
}
.replica :deep(.el-button) {
  height: auto;
  white-space: normal;
  line-height: 1.5;
  margin: 4px;
}
</style>
