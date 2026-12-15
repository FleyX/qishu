<script setup lang="ts">
import { inject, ref, computed, watch, onUnmounted } from "vue";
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
import { write } from "../auth/session";
import type { paths } from "../../openapi";
type API = paths["/api/services"]["post"];
type Query = API["requestBody"]["content"]["application/json"];
type Result = API["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ admin: boolean }>();
const { t } = useI18n();
const units = ref<Result["units"]>([]),
  detail = ref<Result["detail"]>(),
  filter = ref(""),
  notice = ref(""),
  busy = ref(false),
  ticket = ref(""),
  password = ref(""),
  target = ref(""),
  action = ref<Query["action"]>("list");
const rows = computed(() =>
  units.value?.filter((u) =>
    u.name.toLowerCase().includes(filter.value.toLowerCase()),
  ),
);
let generation = 0;
function clear() {
  ticket.value = password.value = target.value = "";
}
async function load(q: Query = { action: "list" }) {
  const id = ++generation;
  clear();
  notice.value = "";
  busy.value = true;
  if (q.action === "list") units.value = [];
  detail.value = undefined;
  try {
    const init = await write(q);
    if (id !== generation) return;
    const r = await request<Result>("services", init);
    if (id !== generation) return;
    if (q.action === "list") units.value = r.units ?? [];
    if (props.admin && r.detail) {
      detail.value = r.detail;
      units.value = units.value?.map((u) =>
        u.name === r.detail?.name ? r.detail : u,
      );
      action.value = q.action;
      ticket.value = r.ticket ?? "";
    }
    if (q.confirmed || r.code !== "ok") notice.value = "sv_" + r.code;
  } catch (e) {
    if (id !== generation) return;
    notice.value = q.confirmed ? "sv_unknown" : "sv_error";
    if (e instanceof ApiError) {
      if ([401, 403].includes(e.status)) {
        units.value = [];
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
    filter.value = "";
    void load();
  },
  { immediate: true },
);
const searchService = inject<() => string>("searchService", () => "");
watch(
  searchService,
  (name) => {
    if (name) filter.value = name;
  },
  { immediate: true },
);
onUnmounted(() => {
  generation++;
  clear();
});
</script>
<template>
  <section>
    <ElInput
      v-model="filter"
      clearable
      :placeholder="t('sv_find')"
      :aria-label="t('sv_find')"
      style="max-width: 22rem"
    />
    <ElButton :disabled="busy" @click="load()">{{ t("refresh") }}</ElButton>
    <p v-if="busy" role="status">{{ t("sv_loading") }}</p>
    <RouterLink v-if="admin" to="/audit">{{ t("audit") }}</RouterLink>
    <p v-if="!admin">{{ t("sv_denied") }}</p>
    <ElAlert
      v-if="notice"
      :title="t(notice)"
      :closable="false"
      :type="notice === 'sv_ok' ? 'success' : 'warning'"
    />
    <article v-if="admin && detail" aria-live="polite">
      <h3>
        {{ detail.name }} · {{ detail.active }} / {{ detail.sub }} ·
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
            :disabled="detail.critical && (target !== detail.name || !password)"
            @click="submit"
            >{{ t("confirm") }}</ElButton
          ></template
        >
      </ElDialog>
    </article>
    <ElTable v-if="rows?.length" :data="rows" row-key="name">
      <ElTableColumn prop="name" :label="t('sv_name')" min-width="220"
        ><template #default="{ row }"
          ><span :data-search-target="row.name"
            ><ElButton
              v-if="admin"
              link
              type="primary"
              :disabled="busy"
              @click="load({ action: 'detail', name: row.name })"
              >{{ row.name }}</ElButton
            ><span v-else>{{ row.name }}</span></span
          ></template
        ></ElTableColumn
      >
      <ElTableColumn :label="t('sv_active')"
        ><template #default="{ row }"
          >{{ row.active }} / {{ row.sub }}</template
        ></ElTableColumn
      >
      <ElTableColumn prop="boot" :label="t('sv_bootState')" />
    </ElTable>
    <p v-else-if="!busy && !notice">{{ t("sv_empty") }}</p>
  </section>
</template>
<style scoped>
article {
  margin-block: 1rem;
  overflow-wrap: anywhere;
}
</style>
