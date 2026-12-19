<script setup lang="ts">
import EditSurface from "../../components/EditSurface.vue";
import { ref, watch, onUnmounted } from "vue";
import { ElButton, ElCheckbox, ElInput } from "element-plus";
import "element-plus/theme-chalk/el-checkbox.css";
import "element-plus/theme-chalk/el-input.css";
import { useI18n } from "vue-i18n";
import { request } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Post = paths["/api/power"]["post"];
type Body = Post["requestBody"]["content"]["application/json"];
type Result = Post["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ admin: boolean }>();
const { t, locale } = useI18n();
const status = ref<Result>(),
  preview = ref<Result>(),
  action = ref<Body["action"]>("status"),
  busy = ref(false),
  notice = ref(""),
  target = ref(""),
  password = ref(""),
  confirmed = ref(false);
const trigger = ref<HTMLElement>();
const scheduling = ref(false);
const confirmation = ref<HTMLElement>();
watch(
  confirmation,
  (form) => {
    if (scheduling.value) form?.focus();
  },
  { flush: "post" },
);
function dismiss() {
  scheduling.value = false;
  at.value = "";
  mode.value = "delay";
  delay.value = 10;
  notice.value = "";
  clear();
}
const delay = ref(10),
  at = ref(""),
  mode = ref("delay");
const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
function describe(plan: NonNullable<Result["plan" | "external"]>) {
  return [
    plan.source === "qishu" ? t("powerLocal") : "systemd-logind",
    plan.source === "qishu" ? plan.id : undefined,
    t("plan_" + plan.action),
    new Date(plan.at * 1000).toLocaleString(locale.value),
    zone,
    t("plan_" + plan.state),
  ]
    .filter(Boolean)
    .join(" · ");
}
function schedule(action: "schedulePoweroff" | "scheduleReboot") {
  const time =
    mode.value === "delay"
      ? Date.now() + Number(delay.value) * 60000
      : new Date(at.value).getTime();
  if (!Number.isFinite(time) || time <= Date.now()) {
    notice.value = "powerExpired";
    return;
  }
  void load({ action, at: Math.ceil(time / 1000) });
}
let generation = 0;
function clear() {
  preview.value = undefined;
  target.value = password.value = "";
  confirmed.value = false;
}
async function load(body: Body) {
  if (!props.admin || busy.value) return;
  if (body.action === "status" || body.ticket) dismiss();
  if (!scheduling.value && document.activeElement instanceof HTMLElement)
    trigger.value = document.activeElement;
  const id = ++generation;
  busy.value = true;
  clear();
  notice.value = "";
  action.value = body.action;
  if (body.action === "status" || body.ticket) status.value = undefined;
  let submitted = false;
  try {
    const init = await write(body);
    if (id !== generation) return;
    submitted = !!body.ticket;
    const result = await request<Result>("power", init);
    if (id !== generation) return;
    if (result.code === "status" && result.host) status.value = result;
    else if (result.code === "scheduled" || result.code === "cancelled") {
      busy.value = false;
      await load({ action: "status" });
      if (generation === id + 1 && !notice.value && props.admin && status.value)
        notice.value = "plan_" + result.code;
    } else if (result.code === "conflict") notice.value = "plan_conflict";
    else if (
      result.code === "preview" &&
      result.ticket &&
      result.host &&
      result.boot &&
      result.impact &&
      (!body.at || result.plan?.at === body.at) &&
      (!body.planId ||
        (result.plan?.source === "qishu" &&
          result.plan.state === "pending" &&
          result.plan.id === body.planId &&
          result.host === status.value?.host &&
          result.plan.action === status.value?.plan?.action &&
          result.plan.at === status.value?.plan?.at))
    )
      preview.value = result;
    else
      notice.value =
        result.code === "accepted"
          ? "powerAccepted"
          : result.code === "expired"
            ? "powerExpired"
            : result.code === "failed"
              ? "powerFailed"
              : "unknown";
  } catch (e) {
    if (id !== generation) return;
    notice.value = message(e);
    if (["unauthorized", "forbidden"].includes(notice.value)) {
      scheduling.value = false;
      status.value = undefined;
    } else if (
      // 重启可能在执行后中断会话复核，此时 503 也不能证明请求失败。
      submitted &&
      ["offline", "invalid_response", "unavailable"].includes(notice.value)
    )
      notice.value = "unknown";
  } finally {
    if (id === generation) busy.value = false;
  }
}
function submit() {
  const p = preview.value;
  if (!p || target.value !== p.host || !password.value || !confirmed.value)
    return;
  void load({
    action: action.value,
    at: action.value.startsWith("schedule") ? p.plan?.at : undefined,
    planId: action.value === "cancelPlan" ? p.plan?.id : undefined,
    host: p.host,
    boot: p.boot,
    ticket: p.ticket,
    confirmed: true,
    confirmTarget: target.value,
    password: password.value,
  });
}
watch(
  () => props.admin,
  (admin) => {
    generation++;
    dismiss();
    status.value = undefined;
    busy.value = false;
    if (admin) void load({ action: "status" });
  },
  { immediate: true },
);
onUnmounted(() => {
  generation++;
  clear();
});
</script>
<template>
  <h1>{{ t("power") }}</h1>
  <section v-if="admin" class="power">
    <ElButton
      type="primary"
      :disabled="busy"
      @click="load({ action: 'status' })"
      >{{ t("refresh") }}</ElButton
    >
    <p v-if="busy" role="status">{{ t("powerLoading") }}</p>
    <p v-if="notice && !scheduling" role="alert">{{ t(notice) }}</p>
    <p>{{ t("powerGuide") }}</p>
    <template v-if="status">
      <div class="q-panel">
        <h2>{{ t("powerHost") }} · {{ status.host }}</h2>
        <div v-if="status.last">
          <h3>{{ t("powerLast") }}</h3>
          <p>
            {{ new Date(status.last.at).toLocaleString(locale) }} ·
            {{ t(status.last.action) }} · {{ t(status.last.result) }}
          </p>
          <p>{{ t("power_" + status.last.evidence) }}</p>
        </div>
        <p v-else>{{ t("powerLast") }} · {{ t("empty") }}</p>
        <h3>{{ t("powerSchedule") }}</h3>
        <p v-if="status.unverified" role="alert">
          {{ t("plan_unverifiedStatus") }}
        </p>
        <p v-if="status.external" class="external">
          {{ describe(status.external) }} · {{ t("powerExternal") }}
        </p>
        <p v-if="status.plan">{{ describe(status.plan) }}</p>
        <p v-if="!status.plan && !status.external && !status.unverified">
          {{ t("empty") }}
        </p>
      </div>
      <div class="immediate">
        <ElButton
          v-for="op in ['reboot', 'poweroff'] as const"
          :key="op"
          :disabled="busy"
          @click="load({ action: op })"
          >{{ t("powerPreview") }} · {{ t("power_" + op) }}</ElButton
        >
      </div>
      <fieldset
        v-if="
          (!status.external && !status.unverified) ||
          status.plan?.state === 'pending'
        "
        class="q-panel"
        :disabled="busy"
      >
        <legend>{{ t("powerSchedule") }}</legend>
        <p>{{ t("powerScheduleHelp") }}</p>
        <ElButton
          v-if="
            status.plan?.source === 'qishu' &&
            status.plan.state === 'pending' &&
            status.plan.id
          "
          @click="load({ action: 'cancelPlan', planId: status.plan.id })"
          >{{ t("power_cancelPlan") }}</ElButton
        >
        <ElButton
          v-else-if="!status.unverified && !status.external"
          @click="
            trigger = $event.currentTarget as HTMLElement;
            scheduling = true;
            notice = '';
          "
          >{{ t("powerSchedule") }}</ElButton
        >
      </fieldset>
    </template>
    <EditSurface
      v-if="scheduling || preview"
      :return-to="trigger"
      :title="t(preview ? 'power_' + action : 'powerSchedule')"
      :busy="busy"
      @cancel="dismiss"
    >
      <fieldset v-if="scheduling && !preview" :disabled="busy">
        <p>{{ t("powerScheduleHelp") }}</p>
        <label
          ><input
            type="radio"
            name="powerTimeMode"
            v-model="mode"
            value="delay"
          />{{ t("powerDelay") }}</label
        >
        <ElInput
          v-if="mode === 'delay'"
          v-model.number="delay"
          type="number"
          min="1"
          :aria-label="t('powerDelay')"
        />
        <label
          ><input
            type="radio"
            name="powerTimeMode"
            v-model="mode"
            value="time"
          />{{ t("powerTime") }} · {{ zone }}</label
        >
        <input
          v-if="mode === 'time'"
          type="datetime-local"
          v-model="at"
          :aria-label="t('powerTime')"
        />
        <div>
          <ElButton
            v-for="op in ['scheduleReboot', 'schedulePoweroff'] as const"
            :key="op"
            @click="schedule(op)"
            >{{ t("powerPreview") }} · {{ t("power_" + op) }}</ElButton
          >
        </div>
        <ElButton @click="dismiss">{{ t("cancel") }}</ElButton>
        <p v-if="notice" role="alert">{{ t(notice) }}</p>
      </fieldset>
      <form
        ref="confirmation"
        tabindex="-1"
        class="q-form"
        v-if="preview"
        @submit.prevent="submit"
      >
        <h2>{{ t("power_" + action) }} · {{ preview.host }}</h2>
        <p v-if="preview.plan">{{ describe(preview.plan) }}</p>
        <p v-if="preview.plan && action !== 'cancelPlan'">
          {{ t("powerScheduleHelp") }}
        </p>
        <p role="alert">
          {{ t(action === "cancelPlan" ? "powerCancelRisk" : "powerRisk") }}
        </p>
        <dl>
          <template v-for="(items, key) in preview.impact" :key="key">
            <dt>{{ t("power_" + key) }}</dt>
            <dd>
              {{
                items === null
                  ? t("unknown")
                  : items.length
                    ? items.join(" · ")
                    : t("powerNone")
              }}
            </dd>
          </template>
        </dl>
        <label
          >{{ t("powerCheck") }}<ElInput v-model="target" autocomplete="off"
        /></label>
        <label
          >{{ t("dir_password")
          }}<ElInput
            v-model="password"
            type="password"
            autocomplete="current-password"
        /></label>
        <ElCheckbox v-model="confirmed">{{ t("confirm") }}</ElCheckbox>
        <div>
          <ElButton @click="dismiss">{{ t("cancel") }}</ElButton>
          <ElButton
            native-type="submit"
            type="danger"
            :disabled="target !== preview.host || !password || !confirmed"
            >{{ t("power_" + action) }}</ElButton
          >
        </div>
      </form></EditSurface
    >
  </section>
  <p v-else role="alert">{{ t("adminOnly") }}</p>
</template>
<style scoped>
h1 {
  font-size: 23px;
  margin: 0 0 var(--q-gap);
}
.power {
  overflow-wrap: anywhere;
}
.power p {
  max-width: 90ch;
}
fieldset {
  max-width: 710px;
  margin: 0;
}
legend {
  font-weight: 600;
}
.immediate {
  margin: var(--q-gap) 0;
}
.external,
[role="alert"] {
  color: var(--el-color-warning);
  font-weight: 600;
}
form {
  margin-top: var(--q-gap);
}
form p,
form label,
dd,
dl {
  margin: 0;
}
form label {
  display: grid;
  gap: 4px;
}
fieldset .el-input {
  max-width: 240px;
}
input[type="datetime-local"] {
  background: var(--el-bg-color);
  color: inherit;
  padding: 8px;
  border: 1px solid var(--el-border-color);
  border-radius: var(--el-border-radius-base);
  margin-bottom: 12px;
}
input {
  color-scheme: inherit;
}
dl {
  display: grid;
  grid-template-columns: minmax(14rem, auto) 1fr;
  gap: 10px;
}
dd {
  overflow-wrap: anywhere;
}
label {
  display: block;
  max-width: 420px;
  margin: 12px 0;
}
</style>
