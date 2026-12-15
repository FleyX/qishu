<script setup lang="ts">
import "element-plus/theme-chalk/el-input.css";
import "element-plus/theme-chalk/el-alert.css";
import "element-plus/theme-chalk/el-overlay.css";
import "element-plus/theme-chalk/el-dialog.css";
import "element-plus/theme-chalk/el-scrollbar.css";
import "element-plus/theme-chalk/el-table.css";
import { ref, computed, watch, onUnmounted } from "vue";
import {
  ElButton,
  ElInput,
  ElDialog,
  ElAlert,
  ElTable,
  ElTableColumn,
} from "element-plus";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type API = paths["/api/processes"]["post"];
type Query = API["requestBody"]["content"]["application/json"];
type Result = API["responses"][200]["content"]["application/json"]["data"];
type Row = NonNullable<Result["rows"]>[number];
const props = defineProps<{ admin: boolean }>();
const { t } = useI18n();
const data = ref<Row[]>([]),
  selected = ref<Row>(),
  search = ref(""),
  cpu = ref(""),
  rss = ref(""),
  sort = ref<"cpu" | "rss">("cpu");
const ticket = ref(""),
  force = ref(false),
  password = ref(""),
  target = ref(""),
  busy = ref(false),
  notice = ref(""),
  partial = ref(false);
const label = computed(() => selected.value?.pid + "@" + selected.value?.start);
const mib = 1048576;
const rows = computed(() =>
  data.value
    .filter(
      (r) =>
        (!search.value ||
          [r.pid, r.name, r.user, r.uid].some((s) =>
            String(s).toLowerCase().includes(search.value.trim().toLowerCase()),
          )) &&
        (!cpu.value || (r.cpu ?? -1) >= Number(cpu.value)) &&
        r.rss >= Number(rss.value) * mib,
    )
    .sort((a, b) => (b[sort.value] ?? -1) - (a[sort.value] ?? -1)),
);
let generation = 0;
function clear() {
  ticket.value = password.value = target.value = "";
  force.value = false;
}
function reset() {
  clear();
  data.value = [];
  selected.value = undefined;
  partial.value = false;
}
async function load(change = false) {
  const id = ++generation;
  const r = selected.value;
  const q: Query =
    change && r
      ? {
          action: force.value ? "force" : "terminate",
          pid: r.pid,
          start: r.start,
          identity: r.identity,
          confirmed: !!ticket.value,
          ticket: ticket.value,
          password: password.value,
          confirmTarget: target.value,
        }
      : { action: props.admin ? "list" : "summary" };
  clear();
  if (!change) reset();
  notice.value = "";
  busy.value = true;
  try {
    const init = await write(q);
    if (id !== generation) return;
    const result = await request<Result>("processes", init);
    if (id !== generation) return;
    if (!change) {
      data.value = result.rows ?? [];
      partial.value = result.code === "partial";
    } else if (result.ticket && props.admin) {
      ticket.value = result.ticket;
      force.value = result.code === "running";
    } else {
      notice.value = "ps_" + result.code;
      if (result.code === "ok") {
        data.value = data.value.filter((x) => x !== r);
        selected.value = undefined;
      }
    }
  } catch (e) {
    if (id !== generation) return;
    notice.value = q.confirmed ? "ps_unknown" : "ps_error";
    if (e instanceof ApiError) {
      if ([401, 403].includes(e.status)) {
        reset();
        search.value = "";
        notice.value = message(e);
      }
      if (e.status === 409) {
        reset();
        notice.value = "ps_changed";
      }
      if ([400, 429].includes(e.status)) notice.value = message(e);
    }
  } finally {
    if (id === generation) busy.value = false;
  }
}
watch(
  () => props.admin,
  () => {
    search.value = "";
    void load();
  },
  { immediate: true },
);
onUnmounted(() => {
  generation++;
  reset();
});
</script>
<template>
  <section>
    <div class="filters">
      <ElInput
        v-if="admin"
        v-model="search"
        clearable
        :placeholder="t('ps_find')"
        :aria-label="t('ps_find')"
      />
      <ElInput
        v-model="cpu"
        type="number"
        min="0"
        :placeholder="t('ps_cpu')"
        :aria-label="t('ps_cpu')"
      />
      <ElInput
        v-model="rss"
        type="number"
        min="0"
        :placeholder="t('ps_mem')"
        :aria-label="t('ps_mem')"
      />
      <ElButton :disabled="busy" @click="load()">{{ t("refresh") }}</ElButton>
      <RouterLink v-if="admin" to="/audit">{{ t("audit") }}</RouterLink>
    </div>
    <p v-if="!admin">{{ t("ps_summary") }}</p>
    <p v-if="busy" role="status">{{ t("loading") }}</p>
    <ElAlert
      v-if="partial"
      :title="t('ps_partial')"
      type="warning"
      :closable="false"
    />
    <ElAlert
      v-if="notice"
      :title="t(notice)"
      :type="notice === 'ps_ok' ? 'success' : 'warning'"
      :closable="false"
    />
    <article v-if="admin && selected" aria-live="polite">
      <strong
        >{{ selected.name || "PID " + selected.pid }} · {{ selected.user }} (UID
        {{ selected.uid }}) · {{ label }}</strong
      >
      <p>
        PPID {{ selected.parent }} · {{ t("ps_group") }}
        {{ selected.group || "—" }} · {{ selected.cpu?.toFixed(2) ?? "—" }}% ·
        {{ (selected.rss / mib).toFixed(2) }} MiB
      </p>
      <ElButton v-if="selected.allowed" :disabled="busy" @click="load(true)">{{
        t("ps_term")
      }}</ElButton>
      <p v-else>{{ t("ps_protected") }}</p>
      <ElDialog
        v-if="ticket"
        :model-value="true"
        :title="t(force ? 'ps_force' : 'ps_term')"
        @close="clear"
      >
        <strong
          >{{ selected.name }} · {{ selected.user }} · {{ t("ps_target") }}
          {{ label }}</strong
        >
        <p>PPID {{ selected.parent }} · {{ selected.group }}</p>
        <p>{{ t("ps_risk") }}</p>
        <template v-if="force">
          <p>{{ t("ps_running") }}</p>
          <ElInput
            v-model="target"
            :placeholder="t('ps_target')"
            :aria-label="t('ps_target')"
          />
          <ElInput
            v-model="password"
            type="password"
            autocomplete="current-password"
            :placeholder="t('password')"
            :aria-label="t('password')"
          />
        </template>
        <template #footer>
          <ElButton @click="clear">{{ t("cancel") }}</ElButton>
          <ElButton
            type="danger"
            :disabled="force && (target !== label || !password)"
            @click="load(true)"
            >{{ t("confirm") }}</ElButton
          >
        </template>
      </ElDialog>
    </article>
    <ElTable v-if="rows.length" :data="rows" max-height="560">
      <ElTableColumn v-if="admin" prop="pid" label="PID" width="100" />
      <ElTableColumn v-if="admin" :label="t('ps_name')"
        ><template #default="{ row }"
          ><ElButton
            link
            type="primary"
            :disabled="busy"
            @click="selected = row as Row"
            >{{ row.name || "PID " + row.pid }}</ElButton
          ></template
        ></ElTableColumn
      >
      <ElTableColumn v-if="admin" :label="t('ps_user')"
        ><template #default="{ row }">{{
          row.user || row.uid
        }}</template></ElTableColumn
      >
      <ElTableColumn v-for="key in ['cpu', 'rss'] as const" :key="key">
        <template #header
          ><ElButton link :aria-pressed="sort === key" @click="sort = key"
            >{{ key === "cpu" ? t("ps_average") : "RSS (MiB)" }}
            {{ sort === key ? "↓" : "" }}</ElButton
          ></template
        >
        <template #default="{ row }">{{
          key === "cpu"
            ? (row.cpu?.toFixed(2) ?? "—")
            : (row.rss / mib).toFixed(2)
        }}</template>
      </ElTableColumn>
    </ElTable>
    <p v-else-if="!busy && !notice">{{ t("ps_empty") }}</p>
  </section>
</template>
<style scoped>
.filters {
  display: flex;
  gap: 12px;
  align-items: center;
  flex-wrap: wrap;
  margin-bottom: 16px;
}
.filters .el-input {
  width: 12rem;
}
article {
  margin-block: 1rem;
  overflow-wrap: anywhere;
}
</style>
