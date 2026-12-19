<script setup lang="ts">
import { computed, ref, watch, onBeforeUnmount } from "vue";
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { ElInput, ElButton, ElCheckbox, ElInputNumber } from "element-plus";
import "element-plus/theme-chalk/el-input.css";
import "element-plus/theme-chalk/el-input-number.css";
import "element-plus/theme-chalk/el-checkbox.css";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import { message, write } from "../auth/session";
import { protectionMessages } from "./protectionMessages";
import Control from "../tasks/Control.vue";
import EditSurface from "../../components/EditSurface.vue";
import ResourceList from "../../components/ResourceList.vue";
import type { paths } from "../../openapi";
type Inventory =
  paths["/api/tasks"]["get"]["responses"][200]["content"]["application/json"]["data"];
type Endpoint = paths["/api/tasks/editor"]["post"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Body = Endpoint["requestBody"]["content"]["application/json"];
const { t: label } = useI18n({ messages: protectionMessages });
const props = defineProps<{ admin: boolean }>();
const { t, te, locale } = useI18n();
const client = useQueryClient();
const { data, error, isFetching, refetch } = useQuery({
  queryKey: ["snapshotSchedules"],
  gcTime: 0,
  retry: false,
  networkMode: "always",
  enabled: computed(() => props.admin),
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
  queryFn: async ({ signal }) => {
    const r = await request<Inventory>("tasks?schedules=true", { signal });
    if (
      !Array.isArray(r.items) ||
      typeof r.partial !== "boolean" ||
      r.mode !== "native"
    )
      throw new Error();
    return r;
  },
});
const rows = computed(() =>
  data.value?.items.filter((x) =>
    /^qishu-snap_[a-z0-9_]{1,35}\.timer$/.test(x.name),
  ),
);
const rules = [
  "recent",
  "hours",
  "hourly",
  "daily",
  "weekly",
  "monthly",
  "yearly",
] as const;
function defaults() {
  return {
    recent: 7,
    hours: 0,
    hourly: 0,
    daily: 0,
    weekly: 0,
    monthly: 0,
    yearly: 0,
  };
}
function initial() {
  return {
    cleanup: false,
    retention: defaults(),
    key: "",
    dataset: "",
    recursive: false,
    calendar: "*-*-* 02:00:00",
    start: "02:00",
    end: "03:00",
    success: "",
    revision: "",
  };
}
const surface = ref<"create" | "edit" | "control">();
const trigger = ref<HTMLElement>();
const denied = ref(false);
const controlling = ref(false);
function revoke() {
  reset();
  denied.value = true;
  notice.value = "forbidden";
}
function start(
  event: MouseEvent,
  mode: NonNullable<typeof surface.value>,
  target?: string,
) {
  if (busy.value || isFetching.value || !props.admin || denied.value) return;
  reset();
  trigger.value = event.currentTarget as HTMLElement;
  surface.value = mode;
  if (target) void submit("openSchedule", target);
}
const form = ref(initial()),
  pending = ref<Result>(),
  saved = ref<Result>(),
  busy = ref(false),
  notice = ref(""),
  password = ref(""),
  confirmName = ref("");
const allDay = computed({
  get: () => form.value.start === "00:00" && form.value.end === "24:00",
  set: (on: boolean) => {
    form.value.start = on ? "00:00" : "02:00";
    form.value.end = on ? "24:00" : "03:00";
  },
});
const name = computed(() => "qishu-snap_" + form.value.key + ".timer");
const ready = computed(
  () =>
    /^[a-z0-9_]{1,35}$/.test(form.value.key) &&
    (!form.value.cleanup ||
      (rules.every((k) => Number.isInteger(form.value.retention[k])) &&
        rules.some((k) => form.value.retention[k] > 0))) &&
    form.value.dataset &&
    form.value.calendar &&
    form.value.start &&
    form.value.end &&
    form.value.start !== form.value.end,
);
let generation = 0;
function cancel() {
  generation++;
  pending.value = undefined;
  password.value = "";
  confirmName.value = "";
  notice.value = "";
}
function dismiss() {
  const revokeTicket = !!pending.value;
  reset();
  if (revokeTicket) void refetch();
}
function reset() {
  surface.value = undefined;
  controlling.value = false;
  cancel();
  form.value = initial();
  saved.value = undefined;
}
watch(() => props.admin, reset);
watch(error, (failure) => {
  if (failure) reset();
});
onBeforeUnmount(cancel);
async function submit(
  action: "openSchedule" | "previewSchedule" | "saveSchedule",
  target = name.value,
) {
  if (busy.value || !props.admin) return;
  const open = action === "openSchedule",
    save = action === "saveSchedule";
  const f = form.value,
    s = pending.value?.schedule;
  const body: Body = {
    action,
    confirmed: save,
    draft: {
      name: target,
      user: "",
      calendar: open ? "" : f.calendar,
      success: open ? "" : f.success,
      revision: open ? "" : f.revision,
      script: "",
      reference: "",
      persistent: false,
      boot: 0,
    },
  };
  if (!open) {
    body.schedule = {
      retention: f.cleanup ? f.retention : undefined,
      dataset: f.dataset,
      recursive: f.recursive,
      start: f.start,
      end: f.end,
    };
    if (s?.ticket) body.version = s.ticket;
    if (save) {
      body.schedule.items = s?.items;
      body.schedule.poolId = s?.poolId;
      body.password = password.value;
      body.confirmName = confirmName.value;
    }
  }
  cancel();
  const current = generation;
  busy.value = true;
  try {
    const init = await write(body);
    if (current !== generation || !props.admin) return;
    const out = await request<Result>("tasks/editor", init);
    if (current !== generation || !props.admin) return;
    if (save) {
      if (out.code !== "ok") throw new Error();
      reset();
      notice.value = out.cleanupPending ? "editor_cleanup" : "editor_saved";
      void client.invalidateQueries({ queryKey: ["tasks"] });
      void refetch();
      return;
    }
    if (!out.schedule || out.draft.name !== target) throw new Error();
    if (open) {
      if (!out.draft.revision) throw new Error();
      saved.value = out;
      form.value = {
        cleanup: !!out.schedule.retention,
        retention: out.schedule.retention ?? defaults(),
        key: target.slice(11, -6),
        calendar: out.draft.calendar,
        success: out.draft.success ?? "",
        revision: out.draft.revision,
        dataset: out.schedule.dataset,
        recursive: out.schedule.recursive,
        start: out.schedule.start,
        end: out.schedule.end,
      };
    } else {
      if (!out.schedule.ticket || !out.schedule.items?.length)
        throw new Error();
      pending.value = out;
    }
  } catch (e) {
    if (current !== generation) return;
    if (open) reset();
    if (e instanceof ApiError && [401, 403].includes(e.status)) revoke();
    notice.value =
      save &&
      (!(e instanceof ApiError) || !e.status || e.code === "editor_unknown")
        ? "scheduleUnknown"
        : e instanceof ApiError && e.status === 409
          ? "scheduleConflict"
          : e instanceof ApiError && e.code === "editor_script"
            ? "scheduleLimit"
            : e instanceof ApiError && te(e.code)
              ? e.code
              : message(e);
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <p v-if="!admin">{{ t("adminOnly") }}</p>
  <section v-else :aria-busy="busy || isFetching">
    <ElButton
      :disabled="busy || isFetching"
      @click="
        reset();
        denied = false;
        refetch();
      "
      >{{ t("refresh") }}</ElButton
    >
    <ElButton
      v-if="data && !error && !denied"
      :disabled="busy"
      :aria-disabled="isFetching"
      type="primary"
      @click="start($event, 'create')"
      >{{ t("scheduleCreate") }}</ElButton
    >
    <p v-if="isFetching || busy" role="status">{{ t("fetching") }}</p>
    <p v-if="error" role="alert">
      {{ t(error instanceof ApiError ? message(error) : "taskError") }}
    </p>
    <template v-else-if="data && !denied">
      <p v-if="data.partial" role="alert">{{ t("taskPartial") }}</p>
      <p v-else-if="!rows?.length">{{ t("scheduleEmpty") }}</p>
      <p v-if="rows?.length">{{ t("scheduleRead") }}</p>
      <p>{{ label("scope") }}</p>
      <ResourceList
        v-if="rows?.length"
        :rows="rows"
        :search-target="(r) => r.name"
        :search-text="(r) => [r.name, ...(r.rules ?? [])].join(' ')"
        :filters="[
          {
            key: 'rule',
            label: label('policy'),
            options: [...new Set(rows.flatMap((r) => r.rules ?? []))].map(
              (value) => ({ value, label: value }),
            ),
            matches: (r, v) => (r.rules ?? []).includes(v),
          },
          {
            key: 'owner',
            label: t('taskOwner'),
            options: ['managed', 'external', 'unknown'].map((value) => ({
              value,
              label: t('task_' + value),
            })),
            matches: (r, v) => (r.owner ?? 'unknown') === v,
          },
        ]"
        v-slot="{ rows: visible }"
      >
        <table class="q-table">
          <thead>
            <tr>
              <th>{{ t("schedules") }}</th>
              <th>{{ t("taskOwner") }}</th>
              <th>{{ t("taskRules") }}</th>
              <th>{{ t("taskBoot") }}</th>
              <th>{{ t("taskNext") }}</th>
              <th>{{ t("remoteActions") }}</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="row in visible"
              :key="row.name"
              :data-search-target="row.name"
            >
              <td>
                {{ row.name }}
              </td>
              <td>{{ t("task_" + (row.owner || "unknown")) }}</td>
              <td>{{ row.rules?.join(" · ") || t("unknown") }}</td>
              <td>
                {{
                  row.boot && te("task_" + row.boot)
                    ? t("task_" + row.boot)
                    : t("unknown")
                }}
              </td>
              <td>
                {{
                  row.nextState === "known" && row.next
                    ? new Date(row.next).toLocaleString(locale)
                    : t(row.boot === "disabled" ? "task_disabled" : "unknown")
                }}
              </td>
              <td>
                <div v-if="row.owner === 'managed'" class="actions">
                  <ElButton
                    :disabled="busy"
                    @click="start($event, 'edit', row.name)"
                    >{{ t("scheduleEdit") }}</ElButton
                  >
                  <ElButton
                    :disabled="busy"
                    @click="start($event, 'control', row.name)"
                    >{{ t("scheduleControl") }}</ElButton
                  >
                </div>
                <RouterLink
                  :to="{ path: '/tasks', query: { timer: row.name } }"
                  >{{ t("runHistory") }}</RouterLink
                >
              </td>
            </tr>
          </tbody>
        </table></ResourceList
      >
      <p>{{ t("scheduleCodes") }}</p>
    </template>
    <p
      v-if="notice && !surface"
      :role="notice === 'editor_saved' ? 'status' : 'alert'"
    >
      {{ t(notice) }}
    </p>
    <EditSurface
      v-if="surface && data && !error && !denied"
      :return-to="trigger"
      :drawer="surface !== 'control'"
      :busy="busy || controlling"
      :title="
        t(
          surface === 'create'
            ? 'scheduleCreate'
            : surface === 'edit'
              ? 'scheduleEdit'
              : 'scheduleControl',
        )
      "
      @cancel="dismiss"
    >
      <p v-if="notice" role="alert">{{ t(notice) }}</p>
      <p v-if="busy" role="status">{{ t("fetching") }}</p>
      <template v-if="surface === 'control'">
        <Control
          v-if="saved"
          :name="saved.draft.name"
          schedule-only
          @busy="controlling = $event"
          @changed="refetch()"
          @denied="revoke"
        />
        <ElButton :disabled="busy || controlling" @click="dismiss">{{
          t("zvol_close")
        }}</ElButton>
      </template>
      <template v-else-if="surface === 'create' || saved">
        <details v-if="saved">
          <summary>
            {{ t("openSchedule") }} · {{ saved.draft.name }} ·
            {{ saved.scheduleId }}
          </summary>
          <ul>
            <li v-for="item in saved.schedule?.items" :key="item.id">
              {{ item.dataset }} · {{ item.id }}
            </li>
          </ul>
        </details>
        <div class="q-panel q-form">
          <fieldset :disabled="busy || !!pending">
            <label
              >{{ t("scheduleName")
              }}<ElInput
                v-model="form.key"
                :disabled="!!form.revision"
                maxlength="35"
            /></label>
            <strong>{{ name }}</strong>
            <label
              >{{ t("sc_dataset") }}<ElInput v-model="form.dataset"
            /></label>
            <ElCheckbox v-model="form.recursive">{{
              t("sc_recursive")
            }}</ElCheckbox>
            <label
              >{{ t("scrubRule") }}<ElInput v-model="form.calendar"
            /></label>
            <p>{{ t("scheduleHint") }}</p>
            <ElCheckbox v-model="allDay">{{ t("scheduleAllDay") }}</ElCheckbox>
            <div v-if="!allDay" class="line">
              <label
                >{{ t("scheduleStart")
                }}<ElInput v-model="form.start" type="time"
              /></label>
              <label
                >{{ t("scheduleEnd") }}<ElInput v-model="form.end" type="time"
              /></label>
            </div>
            <label
              >{{ t("scheduleNext") }}<ElInput v-model="form.success"
            /></label>
            <ElCheckbox v-model="form.cleanup">{{
              t("retention_enable")
            }}</ElCheckbox>
            <template v-if="form.cleanup">
              <p>{{ t("retention_hint") }}</p>
              <div class="line">
                <label v-for="rule in rules" :key="rule"
                  >{{ t("retention_" + rule) }}
                  <ElInputNumber
                    v-model="form.retention[rule]"
                    :aria-label="t('retention_' + rule)"
                    :min="0"
                    :max="1000000"
                    :precision="0"
                    :disabled="busy || !!pending"
                  />
                </label>
              </div>
            </template>
          </fieldset>
        </div>
        <div v-if="!pending" class="line">
          <ElButton
            type="primary"
            :disabled="busy || isFetching || !ready"
            @click="submit('previewSchedule')"
            >{{ t("previewSchedule") }}</ElButton><ElButton
            :disabled="busy"
            @click="reset"
            >{{ t("cancel") }}</ElButton
          >
        </div>
        <div v-else-if="pending.schedule?.items">
          <p>
            {{ pending.zone }} · {{ pending.draft.calendar }} ·
            {{ pending.times.join(" · ") }}
          </p>
          <ul>
            <li v-for="item in pending.schedule.items" :key="item.id">
              {{ item.dataset }} · {{ item.id }}
            </li>
          </ul>
          <template v-if="pending.schedule.retention">
            <p role="alert">{{ t("retention_warning") }}</p>
            <ul v-if="pending.schedule.decisions?.length">
              <li v-for="row in pending.schedule.decisions" :key="row.name">
                {{ row.name }} · {{ t("retention_" + row.action) }} ·
                {{ t("retention_" + row.reason) }}
              </li>
            </ul>
            <p v-else>{{ t("retention_empty") }}</p>
          </template>
          <p>{{ t("scheduleRisk") }} {{ form.start }} – {{ form.end }}</p>
          <label
            >{{ t("editor_target") }} · {{ name
            }}<ElInput v-model="confirmName" autocomplete="off"
          /></label>
          <label
            >{{ t("editor_password")
            }}<ElInput
              v-model="password"
              type="password"
              autocomplete="current-password"
          /></label>
          <ElButton
            type="primary"
            :disabled="!password || confirmName !== name"
            @click="submit('saveSchedule')"
            >{{ t("saveSchedule") }}</ElButton
          >
          <ElButton @click="dismiss">{{ t("cancel") }}</ElButton>
        </div>
      </template>
    </EditSurface>
  </section>
</template>
<style scoped>
section {
  overflow-wrap: anywhere;
}
fieldset {
  border: 0;
  margin: 1rem 0;
  padding: 0;
  max-width: 42rem;
}
label {
  display: block;
  max-width: 42rem;
  margin: 0.6rem 0;
  line-height: 1.8;
}
.line {
  display: flex;
  align-items: center;
  gap: 1rem;
  flex-wrap: wrap;
  margin: 0.6rem 0;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.actions .el-button {
  margin: 0;
}
td a {
  display: block;
}
a {
  color: var(--el-color-primary);
}
</style>
