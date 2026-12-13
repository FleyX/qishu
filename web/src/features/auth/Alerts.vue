<script setup lang="ts">
import { ref } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { ElButton, ElCheckbox } from "element-plus";
import "element-plus/theme-chalk/el-checkbox.css";
import { useI18n } from "vue-i18n";
import { ApiError, request } from "../../api";
import { write, message } from "./session";
import type { paths } from "../../openapi";
type Policy =
  paths["/api/alerts"]["post"]["requestBody"]["content"]["application/json"];
const { t } = useI18n();
const kinds = [
  "cpu",
  "memory",
  "load",
  "temperature",
  "task",
  "collection",
  "smart",
  "protection",
];
const levels = ["info", "warning", "critical"];
const channels = ["inbox", "webhook", "smtp"] as const;
const draft = ref<Policy>(),
  busy = ref(false),
  notice = ref("");
const { isPending, error, refetch } = useQuery({
  queryKey: ["alerts"],
  retry: false,
  gcTime: 0,
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
  queryFn: async ({ signal }) => {
    const p = await request<Policy>("alerts", { signal });
    if (
      !Number.isSafeInteger(p.revision) ||
      kinds.some((k) => !levels.includes(p.rules[k].level)) ||
      levels.some((l) =>
        channels.some((c) => typeof p.routes[l][c] !== "boolean"),
      )
    )
      throw new Error();
    draft.value = p;
    return p.revision;
  },
});
async function save() {
  if (busy.value || !draft.value) return;
  busy.value = true;
  notice.value = "";
  try {
    const result = await request<{ status: string }>(
      "alerts",
      await write(draft.value),
    );
    if (result.status !== "ok") throw new Error();
    draft.value.revision++;
    notice.value = "alertSaved";
  } catch (e) {
    notice.value =
      e instanceof ApiError && e.code === "settings_conflict"
        ? "alertConflict"
        : message(e);
    if (["forbidden", "unauthorized"].includes(notice.value))
      draft.value = undefined;
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <h2>{{ t("alerts") }}</h2>
  <p v-if="isPending">{{ t("alertLoading") }}</p>
  <p v-else-if="error" role="alert">{{ t(message(error)) }}</p>
  <form v-else-if="draft" @submit.prevent="save" @input="notice = ''">
    <p>{{ t("alertHint") }}</p>
    <fieldset :disabled="busy">
      <legend>{{ t("alertRules") }}</legend>
      <div v-for="k in kinds" :key="k" class="rule">
        <ElCheckbox v-model="draft.rules[k].enabled">{{
          t("rule_" + k)
        }}</ElCheckbox>
        <label
          >{{ t("alertLevel") }}
          <select v-model="draft.rules[k].level">
            <option v-for="l in levels" :key="l" :value="l">
              {{ t("level_" + l) }}
            </option>
          </select></label
        >
        <template
          v-if="
            k !== 'task' &&
            k !== 'collection' &&
            k !== 'smart' &&
            k !== 'protection'
          "
        >
          <label
            >{{ t("alertThreshold") }}
            <input
              v-model.number="draft.rules[k].threshold"
              type="number"
              min="0.01"
              step="any"
              :max="k === 'load' ? 1000000 : k === 'temperature' ? 300 : 100"
              required
          /></label>
          <label
            >{{ t("alertSeconds") }}
            <input
              v-model.number="draft.rules[k].seconds"
              type="number"
              min="0"
              max="86400"
              required
          /></label>
        </template>
        <span v-if="k === 'smart'">{{ t("smartAlertHint") }}</span>
      </div>
      <ElCheckbox v-model="draft.recovery">{{ t("alertRecovery") }}</ElCheckbox>
    </fieldset>
    <fieldset :disabled="busy">
      <legend>{{ t("alertRoutes") }}</legend>
      <div v-for="l in levels" :key="l" class="rule">
        <strong>{{ t("level_" + l) }}</strong>
        <ElCheckbox
          v-for="c in channels"
          :key="c"
          v-model="draft.routes[l][c]"
          :aria-label="t('level_' + l) + ' ' + t(c)"
          >{{ t(c) }}</ElCheckbox
        >
      </div>
    </fieldset>
    <fieldset :disabled="busy">
      <legend>{{ t("alertQuiet") }}</legend>
      <div class="rule">
        <label
          >{{ t("rangeStart") }}
          <input type="time" v-model="draft.start" :required="!!draft.end"
        /></label>
        <label
          >{{ t("rangeEnd") }}
          <input type="time" v-model="draft.end" :required="!!draft.start"
        /></label>
        <ElCheckbox v-model="draft.bypass">{{ t("alertBypass") }}</ElCheckbox>
      </div>
    </fieldset>
    <ElButton type="primary" native-type="submit" :loading="busy">{{
      t("alertSave")
    }}</ElButton>
  </form>
  <p role="status">{{ notice ? t(notice) : "" }}</p>
  <ElButton
    :disabled="busy || isPending"
    @click="
      notice = '';
      refetch();
    "
    >{{ t("alertReload") }}</ElButton
  >
</template>
<style scoped>
fieldset {
  border: 1px solid var(--el-border-color);
  border-radius: 6px;
  margin: 12px 0;
  min-width: 0;
}
.rule {
  display: flex;
  gap: 8px 18px;
  align-items: center;
  flex-wrap: wrap;
  margin: 6px 0;
}
.rule > :first-child {
  min-width: 150px;
  margin-right: 0;
}
select,
input {
  font: inherit;
  color: inherit;
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color);
  border-radius: 4px;
  padding: 5px;
  width: 96px;
  color-scheme: light dark;
}
input[type="time"] {
  width: 130px;
}
</style>
