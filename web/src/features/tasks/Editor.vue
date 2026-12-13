<script setup lang="ts">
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
const client = useQueryClient();
const form = ref<Query["draft"]>({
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
  calendar: schedule.value,
  boot: kind.value === "boot" ? seconds.value : 0,
  persistent: kind.value !== "boot" && form.value.persistent,
  reference: reference.value ? form.value.reference : "",
  script: reference.value ? "" : form.value.script,
}));
watch(
  draft,
  () => {
    confirmed.value = false;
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
  if (busy.value) return;
  busy.value = true;
  notice.value = "";
  if (action === "preview") preview.value = undefined;
  const body: Query = {
    action,
    draft:
      action === "preview"
        ? { ...draft.value, script: "", reference: "" }
        : draft.value,
    confirmed: confirmed.value,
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
        form.value = r.draft;
        reference.value = !!r.draft.reference;
        kind.value = r.draft.boot ? "boot" : "custom";
        seconds.value = r.draft.boot || 60;
      } else form.value.user = users.value[0] ?? "";
    } else if (action === "preview") preview.value = r;
    else {
      form.value.revision = r.draft.revision;
      confirmed.value = false;
      notice.value = "editor_saved";
      await client.invalidateQueries({ queryKey: ["tasks"] });
    }
  } catch (e) {
    if (e instanceof ApiError && [401, 403].includes(e.status)) {
      users.value = undefined;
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
    busy.value = false;
  }
}
onMounted(() => send("open"));
</script>
<template>
  <section>
    <RouterLink to="/tasks">{{ t("allTasks") }}</RouterLink>
    <h2>{{ t(name ? "taskEditor" : "newTask") }}</h2>
    <p v-if="busy" role="status">{{ t("fetching") }}</p>
    <ElButton v-if="!busy && !users" @click="send('open')">{{
      t("retry")
    }}</ElButton>
    <p v-if="users && !users.length" role="alert">{{ t("editor_identity") }}</p>
    <form v-else-if="users" @submit.prevent="send('preview')">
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
          }}<select v-model="form.user">
            <option v-for="u in users" :key="u">{{ u }}</option>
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
          }}<input v-model="seconds" type="number" min="1" max="86400" required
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
        <ElCheckbox v-model="confirmed" :disabled="!preview">{{
          t("editor_confirm", { user: form.user })
        }}</ElCheckbox>
        <ElButton
          type="primary"
          :disabled="!preview || !confirmed || busy"
          @click="send('save')"
          >{{ t("saveTask") }}</ElButton
        >
      </fieldset>
    </form>
    <p v-if="notice" role="alert">{{ t(notice) }}</p>
  </section>
</template>
<style scoped>
section {
  max-width: 760px;
  margin-block: 16px;
}
fieldset {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 14px;
  border: 0;
  padding: 0;
  align-items: center;
}
label {
  display: grid;
  gap: 6px;
}
select,
input {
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
