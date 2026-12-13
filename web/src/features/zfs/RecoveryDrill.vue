<script setup lang="ts">
import { onBeforeUnmount, reactive, ref } from "vue";
import { ElButton, ElInput } from "element-plus";
import { useI18n } from "vue-i18n";
import { ApiError, request } from "../../api";
import { message, write } from "../auth/session";
import type { paths } from "../../openapi";

type Endpoint = paths["/api/tasks/editor"]["post"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
const { t } = useI18n();
const fields = reactive({ point: "", calendar: "", window: "", success: "" });
const result = ref<Result>(),
  busy = ref(false),
  notice = ref(""),
  password = ref(""),
  confirmName = ref("");
const panel = ref<HTMLDetailsElement>();
let active = true;
let cancelRequest: RequestInit | undefined;
const cancelBody = { action: "cancelDrill", draft: {}, confirmed: false };
function leave() {
  if (cancelRequest) {
    void request("tasks/editor", cancelRequest).catch(() => {});
    cancelRequest = undefined;
  }
  reset();
}
window.addEventListener("pagehide", leave);
function reset() {
  result.value = undefined;
  password.value = confirmName.value = notice.value = "";
}
async function submit(kind: "preview" | "review" | "confirm" | "cancel") {
  if (busy.value) return;
  const confirmed = kind === "confirm";
  const revision = result.value?.draft.revision ?? "";
  if (confirmed && !revision) return;
  const { point, calendar, window, success } = fields;
  const body =
    kind === "cancel"
      ? cancelBody
      : {
          action: confirmed
            ? calendar
              ? "scheduleDrill"
              : "runDrill"
            : kind + "Drill",
          replication: {
            source: point.split("@")[0],
            target: point,
            direction: "drill",
            recursive: false,
            window,
          },
          allowWake: true,
          confirmed,
          draft: {
            name: "",
            user: "",
            script: "",
            reference: "",
            boot: 0,
            persistent: false,
            calendar,
            success,
            revision: confirmed ? revision : "",
          },
          ...(confirmed && calendar
            ? { password: password.value, confirmName: confirmName.value }
            : {}),
        };
  reset();
  busy.value = true;
  try {
    const init = await write(body);
    cancelRequest =
      kind === "preview"
        ? { ...init, body: JSON.stringify(cancelBody), keepalive: true }
        : undefined;
    const out = await request<Result>("tasks/editor", init);
    if (confirmed) notice.value = calendar ? "repSaved" : "repQueued";
    else if (kind !== "cancel") result.value = out;
  } catch (e) {
    notice.value =
      e instanceof ApiError && e.code === "editor_conflict"
        ? "drillConflict"
        : e instanceof ApiError && e.code.startsWith("editor_")
          ? e.code
          : message(e);
  } finally {
    busy.value = false;
    if ((!active || !panel.value?.open) && result.value?.draft.revision)
      void submit("cancel");
  }
}
onBeforeUnmount(() => {
  active = false;
  window.removeEventListener("pagehide", leave);
  leave();
});
</script>
<template>
  <details
    ref="panel"
    @toggle="
      !($event.target as HTMLDetailsElement).open &&
      result?.draft.revision &&
      submit('cancel')
    "
  >
    <summary>{{ t("drill") }}</summary>
    <p>{{ t("drillHelp") }}</p>
    <div class="fields">
      <label
        v-for="key in ['point', 'calendar', 'window', 'success'] as const"
        :key="key"
        >{{ t(key === "point" ? "drillPoint" : "rep_" + key)
        }}<ElInput v-model="fields[key]" :disabled="busy || !!result"
      /></label>
    </div>
    <p v-if="busy" role="status">{{ t("drillBusy") }}</p>
    <p v-if="notice" role="status">{{ t(notice) }}</p>
    <template v-if="result">
      <p v-if="result.replication?.length">
        {{ t("drillCurrent") }} · GUID {{ result.replication[0]?.guid }}
      </p>
      <p v-else role="alert">{{ t("drillBlocked") }}</p>
      <p v-if="result.times?.length">
        {{ result.zone }} · {{ result.times.join(" · ") }}
      </p>
      <template v-if="result.drill">
        <p>
          {{ new Date(result.drill.at).toLocaleString() }} · GUID
          {{ result.drill.guid || "—" }} ·
          {{ t("drill_" + result.drill.status) }}
        </p>
        <p v-if="!result.drill.current" role="alert">{{ t("drillPast") }}</p>
        <p>
          {{ t(result.drill.readable ? "drillReadable" : "drillUnread") }} ·
          {{ t("sample_" + result.drill.integrity) }} ({{
            result.drill.samples
          }})
        </p>
        <p v-for="name in result.drill.previous" :key="name">
          {{ t("drillLeft") }} · {{ name }}
        </p>
        <p v-if="result.drill.leftover" role="alert">
          {{ t("drillLeft") }} · {{ result.drill.leftover }}
        </p>
      </template>
      <p v-else-if="!result.draft.revision">{{ t("drillEmpty") }}</p>
      <div v-if="result.draft.revision && fields.calendar" class="fields">
        <label>{{ t("drillConfirm") }}<ElInput v-model="confirmName" /></label>
        <label
          >{{ t("password")
          }}<ElInput
            v-model="password"
            type="password"
            autocomplete="current-password"
        /></label>
      </div>
      <ElButton @click="result.draft.revision ? submit('cancel') : reset()">{{
        t("cancel")
      }}</ElButton>
      <ElButton
        v-if="result.draft.revision"
        type="primary"
        @click="submit('confirm')"
        >{{ t(fields.calendar ? "repSchedule" : "repRun") }}</ElButton
      >
    </template>
    <template v-else>
      <ElButton :disabled="busy" @click="submit('review')">{{
        t("repReview")
      }}</ElButton>
      <ElButton :disabled="busy" type="primary" @click="submit('preview')">{{
        t("repPreview")
      }}</ElButton>
    </template>
  </details>
</template>
<style scoped>
details {
  padding: 1rem 0;
  border-bottom: 1px solid var(--el-border-color);
  overflow-wrap: anywhere;
}
summary {
  cursor: pointer;
  font-weight: 600;
}
.fields {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 1rem;
  margin: 1rem 0;
}
</style>
