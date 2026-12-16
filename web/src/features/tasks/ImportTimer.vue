<script setup lang="ts">
import { taskMessages } from "./messages";
import { computed, onMounted, ref } from "vue";
import { ElButton, ElInput, ElCheckbox } from "element-plus";
import { useQueryClient } from "@tanstack/vue-query";
import { useI18n } from "vue-i18n";
import { ApiError, request } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/tasks/editor"]["post"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Query = Endpoint["requestBody"]["content"]["application/json"];
type Item =
  paths["/api/tasks"]["get"]["responses"][200]["content"]["application/json"]["data"]["items"][number];
const props = defineProps<{ name: string; items: Item[] }>();
const { t, te } = useI18n(),
  client = useQueryClient();
const { t: copy } = useI18n({ messages: taskMessages });
const report = ref<ApiError["report"]>();
const plan = ref<Result>(),
  target = ref(""),
  notice = ref(""),
  busy = ref(false),
  done = ref(false),
  reference = ref(false),
  password = ref(""),
  confirmName = ref("");
const pair = computed(() =>
  [props.name, target.value]
    .filter(Boolean)
    .map((name) => ({ name, state: props.items.find((i) => i.name === name) })),
);
function label(state?: string) {
  if (state === "readFailed") return t("ioFailed");
  return !state
    ? t("task_unknown")
    : te("task_" + state)
      ? t("task_" + state)
      : state;
}
async function submit(commit = false) {
  if (busy.value) return;
  const d = plan.value?.draft;
  if (commit && !d) return;
  busy.value = true;
  notice.value = "";
  report.value = undefined;
  if (!commit) target.value = "";
  const body: Query = {
    action: commit ? "import" : "previewImport",
    confirmed: commit,
    draft: {
      source: props.name,
      name: d?.name ?? "",
      user: d?.user ?? "",
      revision: d?.revision ?? "",
      reference: reference.value && d ? d.reference : "",
      calendar: "",
      script: "",
      persistent: false,
      boot: 0,
    },
    ...(commit && d?.user === "root"
      ? { password: password.value, confirmName: confirmName.value }
      : {}),
  };
  plan.value = undefined;
  password.value = "";
  confirmName.value = "";
  reference.value = false;
  try {
    const r = await request<Result>("tasks/editor", await write(body));
    if (r.code !== "ok") throw new Error();
    if (commit) done.value = true;
    else if (r.readOnly) notice.value = "import_" + r.readOnly;
    else if (r.draft?.revision && r.draft.source === props.name) {
      plan.value = r;
      target.value = r.draft.name;
    } else throw new Error();
  } catch (e) {
    notice.value =
      e instanceof ApiError && e.code.startsWith("editor_") && te(e.code)
        ? e.code
        : message(e);
    if (commit && ["offline", "invalid_response"].includes(notice.value))
      notice.value = "editor_unknown";
    if (
      commit &&
      e instanceof ApiError &&
      ["editor_unknown", "editor_restored"].includes(notice.value)
    ) {
      const r = e.report;
      if (
        r &&
        ["stopOld", "disableOld", "enableNew", "startNew", "verify"].includes(
          r.stage,
        ) &&
        [
          "stopNew",
          "restoreLink",
          "restoreOld",
          "verifyBoth",
          "restored",
        ].includes(r.recovery) &&
        (r.recovery === "restored") === (notice.value === "editor_restored")
      )
        report.value = r;
    }
  } finally {
    if (commit) await client.invalidateQueries({ queryKey: ["tasks"] });
    busy.value = false;
  }
}
onMounted(() => submit());
</script>
<template>
  <section class="q-panel">
    <h2>{{ t("importTask") }} · {{ name }}</h2>
    <RouterLink to="/tasks">{{ t("allTasks") }}</RouterLink>
    <template v-if="report">
      <p role="alert">
        {{ t("stage_" + report.stage) }} {{ t("recovery_" + report.recovery) }}
      </p>
      <p v-for="(state, i) in [report.original, report.target]" :key="i">
        {{ i ? target : name }} · {{ t("taskActive") }}
        {{
          label(
            state?.active === "active" || state?.active === "inactive"
              ? state.active
              : undefined,
          )
        }}
        · {{ t("taskBoot") }}
        {{
          label(
            state?.boot === "enabled" || state?.boot === "disabled"
              ? state.boot
              : undefined,
          )
        }}
      </p>
    </template>
    <template v-else-if="notice !== 'editor_unknown'">
      <p
        v-for="item in pair"
        v-show="item.state || notice || done"
        :key="item.name"
      >
        {{ item.name }} · {{ t("taskActive") }}
        {{ label(item.state?.active) }} · {{ t("taskBoot") }}
        {{ label(item.state?.boot) }} ·
        {{ item.state?.rules.join(", ") }}
      </p>
    </template>
    <p v-if="busy" role="status">{{ t("fetching") }}</p>
    <p v-else-if="done" role="status">{{ t("importDone") }} {{ target }}</p>
    <template v-else-if="notice">
      <p v-if="!report" role="alert">{{ t(notice) }}</p>
      <p v-if="target">{{ target }} · {{ t("importCheck") }}</p>
      <p v-if="!report && notice === 'editor_unknown'" role="alert">
        {{ t("importIncomplete") }}
      </p>
      <ElButton @click="submit()">{{ t("retry") }}</ElButton>
    </template>
    <template v-else-if="plan">
      <h3>{{ name }} → {{ target }}</h3>
      <p class="risk">{{ copy("handoff", { source: name, target }) }}</p>
      <p>
        {{ plan.draft.calendar }} · {{ plan.zone }} · {{ t("editor_user") }}
        {{ plan.draft.user }}
      </p>
      <p>{{ plan.times.join(" · ") }}</p>
      <p>
        AccuracySec=1s · Persistent=no · Type=oneshot · NoNewPrivileges=yes ·
        /bin/sh {{ plan.draft.reference }}
      </p>
      <pre tabindex="0">{{ plan.draft.script }}</pre>
      <p>{{ t("importRisk") }}</p>
      <p>{{ t(reference ? "importLinked" : "importCopy") }}</p>
      <ElCheckbox v-model="reference" @change="password = confirmName = ''">{{
        t("importReference")
      }}</ElCheckbox>
      <template v-if="plan.draft.user === 'root'">
        <p role="alert">{{ t("editor_risk", { name: target }) }}</p>
        <label
          >{{ t("editor_target")
          }}<ElInput v-model="confirmName" autocomplete="off"
        /></label>
        <label
          >{{ t("editor_password")
          }}<ElInput
            v-model="password"
            type="password"
            autocomplete="current-password"
        /></label>
      </template>
      <div>
        <ElButton
          type="primary"
          :disabled="
            plan.draft.user === 'root' && (confirmName !== target || !password)
          "
          @click="submit(true)"
          >{{ t("importConfirm") }}</ElButton
        >
        <RouterLink to="/tasks">{{ t("cancel") }}</RouterLink>
      </div>
    </template>
  </section>
</template>
<style scoped>
section {
  max-width: 710px;
  overflow-wrap: anywhere;
}
pre {
  white-space: pre-wrap;
  max-height: 200px;
  overflow: auto;
  background: var(--el-fill-color-light);
  padding: 12px;
}
label:not(.el-checkbox) {
  display: block;
  max-width: 480px;
}
div {
  margin-block: 16px;
}
a {
  color: var(--el-color-primary);
}
div a {
  margin-inline: 12px;
}
.el-checkbox {
  height: auto;
  white-space: normal;
}
.risk {
  color: var(--el-color-warning);
  background: var(--q-attention);
  padding: 12px;
}
[role="alert"] {
  color: var(--el-color-danger);
}
</style>
