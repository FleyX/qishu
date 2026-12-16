<script setup lang="ts">
import { ref, computed, watch, onUnmounted } from "vue";
import {
  ElDrawer,
  ElButton,
  ElInput,
  ElDialog,
  ElAlert,
  ElTable,
  ElTableColumn,
} from "element-plus";
import ResourceList, {
  type ListCriteria,
} from "../../components/ResourceList.vue";
import "element-plus/theme-chalk/el-drawer.css";
import "element-plus/theme-chalk/el-overlay.css";
import "element-plus/theme-chalk/el-dialog.css";
import "element-plus/theme-chalk/el-table.css";
import "element-plus/theme-chalk/el-alert.css";
import { messages } from "./messages";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import { write } from "../auth/session";
import type { paths } from "../../openapi";
type API = paths["/api/services"]["post"];
type Query = API["requestBody"]["content"]["application/json"];
type Result = API["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ admin: boolean }>();
const { t } = useI18n();
type Unit = NonNullable<Result["units"]>[number];
const { t: local } = useI18n({ messages });
const criteria = ref<ListCriteria>({});
const stopped = ref<string[]>(),
  partial = ref(false),
  loaded = ref(false);
const units = ref<Unit[]>([]),
  detail = ref<Result["detail"]>(),
  notice = ref(""),
  busy = ref(false),
  ticket = ref(""),
  password = ref(""),
  target = ref(""),
  action = ref<Query["action"]>("list");
const failed = computed(() => units.value.filter((u) => u.active === "failed"));
const filters = computed(() => [
  {
    key: "alert",
    label: local("alerts"),
    options: [
      { value: "failed", label: local("failed") },
      ...(stopped.value
        ? [{ value: "stopped", label: t("widgetStopped") }]
        : []),
    ],
    matches: (row: Unit, value: string) =>
      value === "failed"
        ? row.active === "failed"
        : !!stopped.value?.includes(row.name),
  },
  ...(["active", "boot"] as const).map((key) => ({
    key,
    label: key === "active" ? local("active") : t("sv_bootState"),
    options: [...new Set(units.value.map((u) => u[key]))]
      .filter(Boolean)
      .sort()
      .map((value) => ({ value, label: value })),
    matches: (row: Unit, value: string) => row[key] === value,
  })),
]);
let generation = 0;
function clear() {
  ticket.value = password.value = target.value = "";
}
async function load(q: Query = { action: "list" }) {
  const id = ++generation;
  clear();
  notice.value = "";
  busy.value = true;
  if (q.action === "list") {
    units.value = [];
    stopped.value = undefined;
    partial.value = loaded.value = false;
    detail.value = undefined;
  }
  try {
    const init = await write(q);
    if (id !== generation) return;
    const r = await request<Result>("services", init);
    if (id !== generation) return;
    if (q.action === "list") {
      if (!["ok", "partial"].includes(r.code)) throw new Error();
      if (props.admin) {
        // 仅使用未解除告警，避免把主动停止或正常退出误判为故障。
        try {
          const names = await request<string[]>("dashboard/stopped");
          if (id !== generation) return;
          if (
            Array.isArray(names) &&
            names.every((n) => typeof n === "string" && n)
          )
            stopped.value = names;
        } catch (e) {
          if (id !== generation) return;
          if (e instanceof ApiError && [401, 403].includes(e.status)) throw e;
        }
      }
      units.value = r.units ?? [];
      if (!stopped.value && criteria.value.filters?.alert === "stopped")
        criteria.value = {
          ...criteria.value,
          filters: { ...criteria.value.filters, alert: "" },
        };

      partial.value = r.code === "partial";
      loaded.value = true;
    }
    if (!r.detail) detail.value = undefined;
    if (props.admin && r.detail) {
      detail.value = r.detail;
      units.value = units.value.map((u) =>
        u.name === r.detail?.name ? r.detail : u,
      );
      action.value = q.action;
      ticket.value = r.ticket ?? "";
    }
    if (q.confirmed || (q.action !== "list" && r.code !== "ok"))
      notice.value = "sv_" + r.code;
  } catch (e) {
    if (id !== generation) return;
    detail.value = undefined;
    notice.value = q.confirmed ? "sv_unknown" : "sv_error";
    if (e instanceof ApiError) {
      if ([401, 403].includes(e.status)) {
        units.value = [];
        loaded.value = false;
        stopped.value = undefined;
        criteria.value = {};
        notice.value = "sv_denied";
      }
      if (e.status === 409) notice.value = "sv_changed";
      if (
        [
          "invalid_credentials",
          "confirmation_required",
          "rate_limited",
        ].includes(e.code)
      )
        notice.value = e.code;
    }
  } finally {
    if (id === generation) busy.value = false;
  }
}
function submit() {
  if (!props.admin || !detail.value || !ticket.value || busy.value) return;
  void load({
    action: action.value,
    name: detail.value.name,
    ticket: ticket.value,
    confirmed: true,
    confirmTarget: target.value,
    password: password.value,
  });
}
watch(
  () => props.admin,
  () => {
    criteria.value = {};
    void load();
  },
  { immediate: true },
);
onUnmounted(() => {
  generation++;
  clear();
});
</script>
<template>
  <h1>{{ t("services") }}</h1>
  <section class="q-panel">
    <div class="tools">
      <strong v-if="loaded">{{ local("failed") }} · {{ failed.length }}</strong>
      <RouterLink v-if="admin" to="/audit">{{ t("audit") }}</RouterLink>
      <ElButton type="primary" :disabled="busy" @click="load()">{{
        t("refresh")
      }}</ElButton>
    </div>
    <p v-if="admin && loaded && !stopped" role="alert">{{ local("stops") }}</p>
    <p v-for="name in stopped" :key="name" role="alert">
      {{ t("widgetStopped") }} · {{ name }}
    </p>
    <p v-if="busy" role="status">{{ t("sv_loading") }}</p>
    <p v-if="!admin">{{ t("sv_denied") }}</p>
    <ElAlert
      v-if="notice"
      :title="t(notice)"
      :closable="false"
      :type="notice === 'sv_ok' ? 'success' : 'warning'"
    />
    <ElDrawer
      :model-value="!!detail && admin"
      :title="detail?.name"
      size="520px"
      :show-close="!busy"
      :close-on-click-modal="!busy"
      :close-on-press-escape="!busy"
      @close="
        detail = undefined;
        clear();
      "
    >
      <article v-if="admin && detail" aria-live="polite">
        <p v-if="busy" role="status">{{ t("sv_loading") }}</p>
        <p v-if="notice" role="alert">{{ t(notice) }}</p>
        <h3>
          {{ detail.active }} / {{ detail.sub }} ·
          {{ detail.boot }}
        </h3>
        <p>{{ t("sv_deps") }} · {{ detail.dependencies.join(" · ") || "—" }}</p>
        <p v-if="detail.reason">
          {{ t("sv_" + detail.reason) }}
          <RouterLink v-if="detail.reason === 'task'" to="/tasks">{{
            t("tasks")
          }}</RouterLink>
        </p>
        <ElButton
          v-for="a in detail.actions"
          :key="a"
          :disabled="busy"
          @click="load({ action: a, name: detail.name })"
          >{{ t("service_" + a) }}</ElButton
        >
        <ElDialog
          append-to-body
          v-if="ticket"
          :model-value="!!ticket"
          :title="t('service_' + action) + ' · ' + detail.name"
          @close="clear"
        >
          <p>{{ detail.dependencies.join(" · ") }}</p>
          <p>{{ t("sv_warn") }}</p>
          <p v-if="action === 'reset-failed'">{{ t("sv_reset") }}</p>
          <template v-if="detail.critical">
            <p>{{ t("sv_danger") }}</p>
            <ElInput
              v-model="target"
              :placeholder="t('sv_target')"
              :aria-label="t('sv_target')"
            />
            <ElInput
              v-model="password"
              type="password"
              autocomplete="current-password"
              :placeholder="t('password')"
              :aria-label="t('password')"
            />
          </template>
          <template #footer
            ><ElButton @click="clear">{{ t("cancel") }}</ElButton
            ><ElButton
              type="danger"
              :disabled="
                detail.critical && (target !== detail.name || !password)
              "
              @click="submit"
              >{{ t("confirm") }}</ElButton
            ></template
          >
        </ElDialog>
      </article>
    </ElDrawer>
    <ResourceList
      v-if="loaded"
      v-model:criteria="criteria"
      :rows="units"
      :partial="partial ? t('sv_partial') : undefined"
      :search-target="(row) => row.name"
      :search-text="(row) => row.name"
      :placeholder="t('sv_find')"
      :filters="filters"
      v-slot="{ rows }"
    >
      <ElTable :data="rows" row-key="name">
        <ElTableColumn prop="name" :label="t('sv_name')" min-width="220"
          ><template #default="{ row }"
            ><span :data-search-target="row.name"
              ><ElButton
                v-if="admin"
                link
                type="primary"
                :aria-disabled="busy"
                @click="!busy && load({ action: 'detail', name: row.name })"
                >{{ row.name }}</ElButton
              ><span v-else>{{ row.name }}</span></span
            ></template
          ></ElTableColumn
        >
        <ElTableColumn :label="local('active')">
          <template #default="{ row }"
            ><span :class="{ failed: row.active === 'failed' }">{{
              row.active
            }}</span></template
          ></ElTableColumn
        >
        <ElTableColumn prop="sub" :label="local('sub')" />
        <ElTableColumn prop="boot" :label="t('sv_bootState')" />
      </ElTable>
    </ResourceList>
  </section>
</template>
<style scoped>
h1 {
  font-size: 23px;
  margin: 0 0 var(--q-gap);
}
.tools {
  display: flex;
  align-items: center;
  gap: 16px;
  margin-bottom: var(--q-gap);
}
.tools button {
  margin-left: auto;
}
.failed,
[role="alert"] {
  color: var(--el-color-danger);
  overflow-wrap: anywhere;
}
:deep(.el-button.is-link) {
  white-space: normal;
  overflow-wrap: anywhere;
  text-align: left;
}
article {
  margin-block: 1rem;
  overflow-wrap: anywhere;
}
</style>
