<script setup lang="ts">
import { ref, computed, onBeforeUnmount, watch } from "vue";
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { ElButton, ElDialog, ElInput, ElCheckbox } from "element-plus";
import "element-plus/theme-chalk/el-dialog.css";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import { write, message } from "../auth/session";
import Control from "../tasks/Control.vue";
import SmartResults from "../disks/SmartResults.vue";
import SmartLast from "../tasks/SmartLast.vue";
import type { paths } from "../../openapi";
type Inventory =
  paths["/api/tasks"]["get"]["responses"][200]["content"]["application/json"]["data"];
type Endpoint = paths["/api/tasks/editor"]["post"];
type Body = Endpoint["requestBody"]["content"]["application/json"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Plan = NonNullable<Body["smart"]>;
defineProps<{
  disks: paths["/api/disks"]["get"]["responses"][200]["content"]["application/json"]["data"]["items"];
}>();
const emit = defineEmits<{ denied: [] }>();
const { t, locale } = useI18n({
  messages: {
    "zh-CN": {
      create: "创建测试计划",
      edit: "编辑计划",
      empty: "暂无 SMART 测试计划",
      short: "短测",
      long: "长测",
      skip: "跳过休眠磁盘（无法核实也跳过）",
      parallel: "同时执行（默认逐盘间隔 60 秒）",
      custom: "自定义",
      calendar: "主机时间 · systemd 日历表达式",
      save: "确认保存",
      target: "选择磁盘（最多 32 块）",
      confirm: "输入完整任务名确认",
      hint: "以 root 独立运行，默认唤醒磁盘。执行成功只表示调度脚本完成，可能包含跳过。",
      name: "计划名（小写字母、数字、下划线）",
      partial: "任务清单不完整",
      failed: "无法核实计划，请刷新后检查。",
    },
    en: {
      create: "Create test plan",
      edit: "Edit plan",
      empty: "No SMART test plans",
      short: "Short",
      long: "Long",
      skip: "Skip sleeping disks and unverified power modes",
      parallel: "Start together (default interval is 60 seconds)",
      custom: "Custom",
      calendar: "Host time · systemd calendar expression",
      save: "Confirm save",
      target: "Select disks (up to 32)",
      confirm: "Enter the full task name to confirm",
      hint: "Runs independently as root and wakes disks by default. A successful script may include skipped disks and does not certify disk health.",
      name: "Plan name (lowercase letters, digits, underscores)",
      partial: "Incomplete task inventory",
      failed: "Unable to verify plan. Refresh to check.",
    },
  },
});
const client = useQueryClient();
const { data, error, isFetching, refetch } = useQuery<Inventory>({
  queryKey: ["tasks"],
  retry: false,
  gcTime: 0,
  refetchInterval: (q) => (q.state.error ? false : 15000),
  queryFn: ({ signal }) => request<Inventory>("tasks", { signal }),
});
const items = computed(
  () =>
    data.value?.items.filter(
      (i) =>
        i.owner === "managed" &&
        /^qishu-smart_[a-z0-9_]{1,33}\.timer$/.test(i.name),
    ) ?? [],
);
const blank = (): Plan => ({
  targets: [],
  test: "short",
  skip: false,
  parallel: false,
});
const plan = ref(blank()),
  suffix = ref(""),
  revision = ref(""),
  calendar = ref("daily"),
  password = ref(""),
  confirmation = ref(""),
  control = ref(""),
  notice = ref(""),
  saved = ref(false),
  busy = ref(false),
  visible = ref(false);
const name = computed(() => "qishu-smart_" + suffix.value + ".timer");
const valid = computed(
  () =>
    /^[a-z0-9_]{1,33}$/.test(suffix.value) &&
    confirmation.value === name.value &&
    password.value &&
    calendar.value &&
    plan.value.targets.length &&
    plan.value.targets.length <= 32,
);
const active = ref(true);
onBeforeUnmount(() => {
  active.value = false;
  clear();
});
function clear() {
  password.value =
    confirmation.value =
    notice.value =
    suffix.value =
    revision.value =
    control.value =
      "";
  plan.value = blank();
  calendar.value = "daily";
}
async function send(action: "openSmart" | "saveSmart") {
  const save = action === "saveSmart";
  const body: Body = {
    action,
    confirmed: save,
    draft: {
      name: name.value,
      revision: revision.value,
      calendar: save ? calendar.value : "",
      user: "",
      reference: "",
      script: "",
      boot: 0,
      persistent: false,
    },
    ...(save
      ? {
          smart: { ...plan.value, targets: [...plan.value.targets] },
          password: password.value,
          confirmName: confirmation.value,
        }
      : {}),
  };
  password.value = confirmation.value = "";
  const init = await write(body);
  if (!active.value) throw new Error();
  const r = await request<Result>("tasks/editor", init);
  if (!active.value || r.code !== "ok") throw new Error();
  return r;
}
function deny() {
  if (!active.value) return;
  active.value = false;
  visible.value = saved.value = false;
  clear();
  emit("denied");
}
watch(
  error,
  (e) => {
    if (e instanceof ApiError && [401, 403].includes(e.status)) deny();
  },
  { immediate: true, flush: "sync" },
);
function fail(e: unknown, saving = false) {
  if (!active.value) return;
  if (
    saving &&
    e instanceof ApiError &&
    e.status === 401 &&
    e.code === "invalid_credentials"
  ) {
    notice.value = "wrong_current_password";
    return;
  }
  if (e instanceof ApiError && [401, 403].includes(e.status)) {
    deny();
    return;
  }
  if (saving && (!(e instanceof ApiError) || !e.status)) {
    notice.value = "editor_unknown";
    return;
  }
  notice.value =
    e instanceof ApiError && e.code.startsWith("editor_")
      ? e.code
      : e instanceof ApiError
        ? message(e)
        : "failed";
}
async function open(timer?: string) {
  clear();
  saved.value = false;
  if (timer) {
    busy.value = true;
    suffix.value = timer.slice(12, -6);
    try {
      const r = await send("openSmart");
      if (
        !active.value ||
        !r.smart ||
        !r.draft.revision ||
        r.draft.name !== timer
      )
        throw new Error();
      plan.value = r.smart;
      calendar.value = r.draft.calendar;
      revision.value = r.draft.revision;
    } catch (e) {
      fail(e);
      return;
    } finally {
      busy.value = false;
    }
  }
  visible.value = true;
}
function changed() {
  visible.value = false;
  void client.invalidateQueries({ queryKey: ["tasks"] });
  void client.invalidateQueries({ queryKey: ["taskHistory"] });
}
async function save() {
  if (!valid.value || busy.value) return;
  busy.value = true;
  notice.value = "";
  try {
    await send("saveSmart");
    if (!active.value) return;
    saved.value = true;
    changed();
  } catch (e) {
    fail(e, true);
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <section v-if="active" class="q-panel" :aria-busy="isFetching">
    <ElButton
      type="primary"
      :disabled="busy || !!error || !data"
      @click="open()"
      >{{ t("create") }}</ElButton
    >
    <ElButton :disabled="isFetching" @click="refetch()">{{
      t("refresh")
    }}</ElButton>
    <p>{{ t("hint") }}</p>
    <p role="status" v-if="saved">{{ t("editor_saved") }}</p>
    <p role="alert" v-if="notice && !visible">{{ t(notice) }}</p>
    <p role="alert" v-if="error">{{ t("taskError") }}</p>
    <p v-else-if="!data">{{ t("fetching") }}</p>
    <template v-else>
      <p role="alert" v-if="data.partial">{{ t("partial") }}</p>
      <p v-if="!items.length && !data.partial">{{ t("empty") }}</p>
      <article v-for="item in items" :key="item.name">
        <strong>{{ item.name }}</strong> · {{ item.rules.join(", ") }} ·
        {{
          t(item.active === "readFailed" ? "ioFailed" : "task_" + item.active)
        }}
        · {{ t(item.boot === "readFailed" ? "ioFailed" : "task_" + item.boot) }}
        <p>
          {{ t("taskNext") }} ·
          {{
            item.nextState === "known" && item.next
              ? new Date(item.next).toLocaleString(locale)
              : t(
                  item.nextState === "failed"
                    ? "ioFailed"
                    : "task_" + item.nextState,
                )
          }}
        </p>
        <SmartLast :name="item.name" @denied="deny" /><SmartResults
          :timer="item.name"
          @denied="deny"
        />
        <ElButton :disabled="busy" @click="open(item.name)">{{
          t("edit")
        }}</ElButton>
        <ElButton
          :disabled="busy"
          @click="
            clear();
            saved = false;
            control = item.name;
            visible = true;
          "
          >{{ t("taskControl") }}</ElButton
        >
      </article>
    </template>
    <ElDialog
      v-model="visible"
      destroy-on-close
      :title="control ? t('taskControl') : revision ? t('edit') : t('create')"
      width="min(600px, 92vw)"
      top="5vh"
      :close-on-click-modal="false"
      :close-on-press-escape="!busy"
      :show-close="!busy"
      @closed="clear"
    >
      <Control
        v-if="control"
        :name="control"
        smart
        @busy="busy = $event"
        @changed="client.invalidateQueries({ queryKey: ['taskHistory'] })"
        @denied="deny"
      />
      <form v-else @submit.prevent="save">
        <label
          >{{ t("name")
          }}<ElInput v-model="suffix" maxlength="33" :disabled="!!revision"
        /></label>
        <fieldset>
          <legend>{{ t("target") }}</legend>
          <label
            v-for="disk in disks.filter(
              (d) =>
                d.fingerprint &&
                d.identity === 'known' &&
                d.state === 'online' &&
                /^(sd|nvme)/.test(d.name),
            )"
            :key="disk.name"
            ><input
              v-model="plan.targets"
              type="checkbox"
              :value="disk.fingerprint"
            />{{ disk.name }} · {{ disk.model }} ·
            {{ disk.fingerprint?.slice(0, 12) }}</label
          >
          <label
            v-for="id in plan.targets.filter(
              (id) =>
                !disks.some(
                  (d) => d.fingerprint === id && d.state === 'online',
                ),
            )"
            :key="id"
            ><input v-model="plan.targets" type="checkbox" :value="id" />{{
              t("task_unknown")
            }}
            · {{ id.slice(0, 12) }}</label
          >
        </fieldset>
        <label v-for="kind in ['short', 'long']" :key="kind"
          ><input v-model="plan.test" type="radio" :value="kind" />{{
            t(kind)
          }}</label
        >
        <div>
          <ElButton
            v-for="preset in ['daily', 'weekly', 'monthly']"
            :key="preset"
            @click="calendar = preset"
            >{{ t("retention_" + preset) }}</ElButton
          >
        </div>
        <label
          >{{ t("custom") }} · {{ t("calendar")
          }}<ElInput v-model="calendar" placeholder="Mon *-*-* 02:00:00"
        /></label>
        <ElCheckbox v-model="plan.skip">{{ t("skip") }}</ElCheckbox>
        <ElCheckbox v-model="plan.parallel">{{ t("parallel") }}</ElCheckbox>
        <label
          >{{ t("confirm") }} · {{ name }}<ElInput v-model="confirmation"
        /></label>
        <label
          >{{ t("password")
          }}<ElInput
            type="password"
            autocomplete="current-password"
            v-model="password"
        /></label>
        <p role="alert" v-if="notice">{{ t(notice) }}</p>
        <div>
          <ElButton :disabled="busy" @click="visible = false">{{
            t("cancel")
          }}</ElButton><ElButton
            type="primary"
            native-type="submit"
            :disabled="!valid || busy"
            >{{ t("save") }}</ElButton
          >
        </div>
      </form>
    </ElDialog>
  </section>
</template>
<style scoped>
article {
  padding: 16px 0;
  border-top: 1px solid var(--el-border-color);
  overflow-wrap: anywhere;
}
form {
  display: grid;
  gap: 10px;
  max-height: 72vh;
  overflow: auto;
}
fieldset {
  max-height: 150px;
  overflow: auto;
  border: 1px solid var(--el-border-color);
}
fieldset label {
  display: block;
}
</style>
