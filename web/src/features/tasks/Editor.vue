<script setup lang="ts">
import { taskMessages } from "./messages";
import { computed, ref, watch, onMounted } from "vue";
import { useI18n } from "vue-i18n";
import { useQueryClient } from "@tanstack/vue-query";
import { ElButton, ElInput, ElCheckbox } from "element-plus";
import "element-plus/theme-chalk/el-input.css";
import "element-plus/theme-chalk/el-checkbox.css";
import { request, ApiError } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/tasks/editor"]["post"];
type Query = Endpoint["requestBody"]["content"]["application/json"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ name: string }>();
const { t, te } = useI18n();
const { t: copy } = useI18n({ messages: taskMessages });
const client = useQueryClient();
const form = ref<Query["draft"]>({
  timeout: 0,
  retries: 0,
  interval: 60,
  success: "",
  retain: 20,
  name: props.name,
  user: "",
  calendar: "daily",
  boot: 0,
  script: "",
  reference: "",
  revision: "",
  persistent: false,
});
const users = ref<string[]>(),
  busy = ref(false),
  notice = ref(""),
  confirmed = ref(false),
  reference = ref(false);
const saved = ref<Result["draft"]>();
const version = ref(""),
  compared = ref(""),
  password = ref(""),
  confirmName = ref("");
const privileged = computed(
  () =>
    form.value.user === "root" ||
    saved.value?.user === "root" ||
    version.value.startsWith("r"),
);
const history = computed(
  () =>
    saved.value?.history?.split(",").slice(saved.value.reference ? 0 : 1) ?? [],
);
function resetConfirmation() {
  confirmed.value = false;
  password.value = "";
  confirmName.value = "";
}
watch(
  version,
  () => {
    compared.value = "";
    resetConfirmation();
  },
  { flush: "sync" },
);
function load(d: Result["draft"]) {
  saved.value = { ...d };
  form.value = {
    timeout: 0,
    retries: 0,
    interval: 60,
    success: "",
    ...d,
    retain: d.retain ?? 20,
  };
  reference.value = !!d.reference;
  kind.value = d.boot ? "boot" : "custom";
  seconds.value = d.boot || 60;
  version.value = "";
}
const preview = ref<Result>();
const kinds = ["minute", "hour", "day", "week", "month", "custom", "boot"];
const kind = ref("day"),
  clock = ref("00:00"),
  weekday = ref("Mon"),
  day = ref(1),
  minute = ref(0),
  seconds = ref(60);
const schedule = computed(() => {
  switch (kind.value) {
    case "minute":
      return "minutely";
    case "hour":
      return "*-*-* *:" + minute.value + ":00";
    case "day":
      return "*-*-* " + clock.value;
    case "week":
      return weekday.value + " *-*-* " + clock.value;
    case "month":
      return "*-*-" + day.value + " " + clock.value;
    case "boot":
      return "";
    default:
      return form.value.calendar;
  }
});
const draft = computed(() => ({
  ...form.value,
  interval: form.value.retries ? form.value.interval : 0,
  calendar: schedule.value,
  boot: kind.value === "boot" ? seconds.value : 0,
  persistent: kind.value !== "boot" && form.value.persistent,
  reference: reference.value ? form.value.reference : "",
  script: reference.value ? "" : form.value.script,
}));
function inRange(value: number | undefined, min: number, max: number) {
  return (
    value !== undefined &&
    Number.isInteger(value) &&
    value >= min &&
    value <= max
  );
}
const policyValid = computed(
  () =>
    inRange(form.value.timeout, 0, 86400) &&
    inRange(form.value.retries, 0, 10) &&
    (!form.value.retries || inRange(form.value.interval, 1, 86400)),
);
const changed = computed(
  () =>
    saved.value &&
    (draft.value.user !== saved.value.user ||
      draft.value.calendar !== saved.value.calendar ||
      draft.value.boot !== saved.value.boot ||
      draft.value.persistent !== saved.value.persistent ||
      draft.value.script !== saved.value.script ||
      draft.value.reference !== saved.value.reference ||
      draft.value.timeout !== (saved.value.timeout ?? 0) ||
      draft.value.retries !== (saved.value.retries ?? 0) ||
      (!!draft.value.retries &&
        draft.value.interval !== (saved.value.interval ?? 60)) ||
      draft.value.success !== (saved.value.success ?? "") ||
      draft.value.retain !== (saved.value.retain ?? 20)),
);
watch(
  draft,
  () => {
    resetConfirmation();
    version.value = "";
    notice.value = "";
  },
  { flush: "sync" },
);
watch(
  () => [schedule.value, seconds.value, form.value.persistent] as const,
  () => {
    preview.value = undefined;
  },
  { flush: "sync" },
);
async function send(action: Query["action"]) {
  if (busy.value || (action === "save" && !form.value.user)) return;
  busy.value = true;
  notice.value = "";
  if (action === "preview") preview.value = undefined;
  const body: Query = {
    action,
    draft:
      action === "preview" || action === "compare"
        ? { ...draft.value, script: "", reference: "" }
        : draft.value,
    confirmed: confirmed.value,
    version:
      action === "compare" || action === "save" ? version.value : undefined,
    ...(action === "save" && privileged.value
      ? { password: password.value, confirmName: confirmName.value }
      : {}),
  };
  try {
    const r = await request<Result>("tasks/editor", await write(body));
    if (r.code !== "ok") {
      notice.value = te("editor_" + r.code)
        ? "editor_" + r.code
        : "editor_unavailable";
      return;
    }
    if (action === "open") {
      users.value = r.users ?? [];
      if (props.name) {
        load(r.draft);
      } else form.value.user = users.value[0] ?? "";
    } else if (action === "preview") preview.value = r;
    else if (action === "compare") compared.value = r.draft.script;
    else {
      load(r.draft);
      confirmed.value = false;
      notice.value = r.cleanupPending ? "editor_cleanup" : "editor_saved";
      await client.invalidateQueries({ queryKey: ["tasks"] });
    }
  } catch (e) {
    if (
      e instanceof ApiError &&
      [
        "invalid_credentials",
        "confirmation_required",
        "rate_limited",
        "invalid_request",
      ].includes(e.code)
    )
      notice.value = message(e);
    else if (e instanceof ApiError && [401, 403].includes(e.status)) {
      users.value = undefined;
      saved.value = undefined;
      compared.value = "";
      form.value.script = "";
      form.value.reference = "";
      notice.value = message(e);
    } else if (
      e instanceof ApiError &&
      e.code.startsWith("editor_") &&
      te(e.code)
    ) {
      notice.value = e.code;
    } else notice.value = action === "save" ? "editor_unknown" : message(e);
  } finally {
    if (action === "save") resetConfirmation();
    busy.value = false;
  }
}
onMounted(() => send("open"));
</script>
<template>
  <section>
    <RouterLink to="/tasks">{{ t("allTasks") }}</RouterLink>

    <p v-if="busy" role="status">{{ t("fetching") }}</p>
    <ElButton v-if="!busy && !users" @click="send('open')">{{
      t("retry")
    }}</ElButton>
    <p v-if="users && !form.user" role="alert">{{ t("editor_identity") }}</p>
    <div class="layout" v-if="users">
      <form class="q-panel" @submit.prevent="send('preview')">
        <h2>systemd · {{ t(name ? "taskEditor" : "newTask") }}</h2>
        <fieldset :disabled="busy">
          <label
            >{{ t("taskName")
            }}<ElInput
              v-model="form.name"
              :disabled="!!form.revision"
              placeholder="qishu-backup.timer"
              required
          /></label>
          <label
            >{{ t("editor_user")
            }}<select v-model="form.user" required>
              <option v-if="!users.length" value="" disabled>
                {{ t("editor_selectUser") }}
              </option>
              <option v-for="u in users" :key="u">{{ u }}</option>
              <option value="root">root</option>
            </select></label
          >
          <p>{{ t("editor_groups") }}</p>
          <label
            >{{ t("taskRules")
            }}<select v-model="kind">
              <option v-for="k in kinds" :key="k" :value="k">
                {{ t("editor_" + k) }}
              </option>
            </select></label
          >
          <label v-if="kind === 'week'"
            >{{ t("editor_weekday")
            }}<select v-model="weekday">
              <option
                v-for="(v, i) in [
                  'Mon',
                  'Tue',
                  'Wed',
                  'Thu',
                  'Fri',
                  'Sat',
                  'Sun',
                ]"
                :key="v"
                :value="v"
              >
                {{ t("editor_days").split(" ")[i] }}
              </option>
            </select></label
          >
          <label v-if="kind === 'month'"
            >{{ t("editor_date")
            }}<input type="number" min="1" max="31" required v-model="day"
          /></label>
          <label v-if="kind === 'hour'"
            >{{ t("editor_offset")
            }}<input type="number" min="0" max="59" required v-model="minute"
          /></label>
          <label v-if="['day', 'week', 'month'].includes(kind)"
            >{{ t("time") }}<input v-model="clock" required type="time"
          /></label>
          <label v-if="kind === 'custom'"
            >OnCalendar<ElInput v-model="form.calendar" required
          /></label>
          <label v-if="kind === 'boot'"
            >{{ t("editor_delay")
            }}<input
              v-model="seconds"
              type="number"
              min="1"
              max="86400"
              required
          /></label>
          <ElCheckbox v-else v-model="form.persistent">{{
            t("editor_catch")
          }}</ElCheckbox>
          <ElButton native-type="submit">{{ t("editor_preview") }}</ElButton>
          <div v-if="preview" role="status">
            {{ preview.zone }} ·
            {{ schedule || t("editor_relative", { seconds }) }}
            <ol>
              <li v-for="v in preview.times" :key="v">{{ v }}</li>
            </ol>
          </div>
          <ElCheckbox v-model="reference">{{ t("editor_ref") }}</ElCheckbox>
          <label v-if="reference"
            >{{ t("editor_path")
            }}<ElInput v-model="form.reference" placeholder="/opt/backup.sh"
          /></label>
          <label v-else
            >{{ t("editor_shell")
            }}<ElInput
              v-model="form.script"
              type="textarea"
              :rows="5"
              spellcheck="false"
          /></label>
          <label
            >{{ t("editor_retain")
            }}<input
              type="number"
              min="1"
              max="100"
              required
              v-model="form.retain"
          /></label>

          <label
            >{{ t("attemptTimeout")
            }}<input
              name="timeout"
              type="number"
              min="0"
              max="86400"
              v-model="form.timeout"
              required
          /></label>
          <label
            >{{ t("retryCount")
            }}<input
              name="retries"
              type="number"
              min="0"
              max="10"
              v-model="form.retries"
              required
          /></label>
          <label v-if="form.retries"
            >{{ t("retryInterval")
            }}<input
              name="interval"
              type="number"
              min="1"
              max="86400"
              v-model="form.interval"
              required
          /></label>
          <label
            >{{ t("successTarget")
            }}<ElInput
              v-model.trim="form.success"
              placeholder="qishu-next.timer"
          /></label>
          <div v-if="saved">
            <p v-if="!history.length">{{ t("editor_empty") }}</p>
            <template v-else>
              <label
                >{{ t("editor_versions") }}
                <select
                  :disabled="changed"
                  v-model="version"
                  @change="version && send('compare')"
                >
                  <option value="">{{ t("editor_edit") }}</option>
                  <option v-for="(id, i) in history" :key="id" :value="id">
                    {{ i + 1 }} · {{ id.slice(1, 17) }}
                    {{ id.startsWith("r") ? "(root)" : "" }}
                  </option>
                </select></label
              >
              <ElButton v-if="changed" @click="load(saved)">{{
                t("editor_reset")
              }}</ElButton>
              <template v-if="compared">
                <div class="compare">
                  <div>
                    {{ t("editor_live") }}
                    <pre tabindex="0">{{
                      saved.reference || saved.script
                    }}</pre>
                  </div>
                  <div>
                    {{ t("editor_previous") }}
                    <pre tabindex="0">{{ compared }}</pre>
                  </div>
                </div>
                <p>{{ t("editor_restoreHint", { user: saved.user }) }}</p>
              </template></template
            >
          </div>
          <div v-if="privileged">
            <p>{{ t("editor_risk", { name: form.name }) }}</p>
            <label
              >{{ t("editor_target")
              }}<ElInput v-model="confirmName" autocomplete="off"
            /></label>
            <label
              >{{ t("editor_password")
              }}<ElInput
                type="password"
                v-model="password"
                autocomplete="current-password"
            /></label>
          </div>
          <ElCheckbox v-model="confirmed" :disabled="!preview">{{
            t("editor_confirm", { user: form.user })
          }}</ElCheckbox>
          <ElButton
            type="primary"
            :disabled="
              !form.user ||
              !preview ||
              !confirmed ||
              busy ||
              (!!version && !compared) ||
              (privileged && (!password || confirmName !== form.name)) ||
              !policyValid ||
              !form.retain ||
              form.retain < 1 ||
              form.retain > 100
            "
            @click="send('save')"
            >{{ t(version ? "editor_restore" : "saveTask") }}</ElButton
          >
        </fieldset>
      </form>
      <aside class="q-panel">
        <h2>{{ copy("limits") }}</h2>
        <strong
          ><template v-if="form.name">{{ form.name }} · </template
          >{{ form.user || t("unknown") }}</strong
        >
        <p>{{ copy("independent") }}</p>
        <p>
          {{ copy("single") }} ·
          {{ copy("retries", { count: draft.retries ?? 0 }) }}
        </p>
        <p>{{ t("policyHint") }}</p>
        <h3>{{ copy("review") }}</h3>
        <p>{{ schedule || t("editor_relative", { seconds }) }}</p>
        <p>{{ draft.persistent ? t("editor_catch") : copy("disabled") }}</p>
        <p>{{ t("successChild") }} · {{ draft.success || t("controlNone") }}</p>
        <p v-if="privileged" class="risk">
          {{ t("editor_risk", { name: form.name }) }}
        </p>
      </aside>
    </div>
    <p v-if="notice" role="alert">{{ t(notice) }}</p>
  </section>
</template>
<style scoped>
.compare {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}
pre {
  max-height: 240px;
  overflow: auto;
  background: var(--el-fill-color-light);
  padding: 8px;
}
fieldset > div {
  min-width: 0;
}
a {
  color: var(--el-color-primary);
}
.layout {
  display: grid;
  grid-template-columns: minmax(0, 710px) minmax(310px, 420px);
  align-items: start;
  gap: var(--q-gap);
  margin-top: var(--q-gap);
  overflow-wrap: anywhere;
}
aside {
  position: sticky;
  top: var(--q-gap);
  max-height: calc(100vh - 150px);
  overflow: auto;
}
.risk {
  color: var(--el-color-warning);
}
.el-checkbox {
  display: flex;
  height: auto;
  white-space: normal;
}
.el-checkbox :deep(.el-checkbox__label) {
  white-space: normal;
  overflow-wrap: anywhere;
}
fieldset {
  min-width: 0;
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px;
  border: 0;
  padding: 0;
  align-items: center;
}
label:not(.el-checkbox) {
  display: grid;
  gap: 6px;
}
select,
input {
  min-width: 0;
  color: var(--el-text-color-primary);
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color);
  border-radius: 4px;
  padding: 7px;
}
fieldset > div,
fieldset > label:has(textarea),
fieldset > label:has(.el-input),
.el-checkbox {
  grid-column: 1/-1;
}
.el-button {
  justify-self: start;
}
[role="alert"] {
  overflow-wrap: anywhere;
}
</style>
