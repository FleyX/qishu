<script setup lang="ts">
import EditSurface from "../../components/EditSurface.vue";
import { ref } from "vue";
import { useQueryClient } from "@tanstack/vue-query";
import { useI18n } from "vue-i18n";
import { ElButton, ElInputNumber } from "element-plus";
import "element-plus/theme-chalk/el-input.css";
import "element-plus/theme-chalk/el-input-number.css";
import { ApiError, request } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Change =
  paths["/api/monitor"]["post"]["requestBody"]["content"]["application/json"];
const props = defineProps<{ policy: Change["policy"] }>();
const emit = defineEmits<{ denied: [status: number] }>();
const client = useQueryClient();
const { t } = useI18n();
const busy = ref(false),
  notice = ref("");
const draft = ref<Change>();
function edit() {
  notice.value = "";
  draft.value = { previous: { ...props.policy }, policy: { ...props.policy } };
}
async function save() {
  if (!draft.value || busy.value) return;
  busy.value = true;
  notice.value = "";
  try {
    await request("monitor", await write(draft.value));
    draft.value = undefined;
    notice.value = "policySaved";
  } catch (e) {
    if (e instanceof ApiError && [401, 403].includes(e.status))
      emit("denied", e.status);
    notice.value =
      e instanceof ApiError && e.status === 409
        ? "samplingConflict"
        : message(e);
  } finally {
    await client.invalidateQueries({ queryKey: ["monitor"] });
    busy.value = false;
  }
}
</script>
<template>
  <el-button :disabled="busy" @click="edit">{{ t("sampling") }}</el-button>
  <EditSurface
    v-if="draft"
    :title="t('sampling')"
    :busy="busy"
    @cancel="
      draft = undefined;
      notice = '';
    "
    ><form @submit.prevent="save">
      <label
        >{{ t("activeSeconds") }}
        <el-input-number
          :aria-label="t('activeSeconds')"
          v-model="draft.policy.activeSeconds"
          :min="5"
          :max="30"
          :precision="0"
          :disabled="busy"
      /></label>
      <label
        >{{ t("idleSampling") }}
        <el-input-number
          :aria-label="t('idleSampling')"
          v-model="draft.policy.idleSeconds"
          :min="60"
          :max="600"
          :precision="0"
          :disabled="busy"
      /></label>
      <label
        >{{ t("retentionDays") }}
        <el-input-number
          v-model="draft.policy.retentionDays"
          :min="1"
          :max="365"
          :precision="0"
          :disabled="busy"
          :aria-label="t('retentionDays')"
      /></label>
      <label
        ><input
          type="checkbox"
          v-model="draft.policy.historyDisabled"
          :disabled="busy"
        />{{ t("historyDisabled") }}</label
      >
      <small>{{ t("retentionHint") }}</small>
      <el-button
        native-type="submit"
        type="primary"
        :loading="busy"
        :disabled="
          !draft.policy.retentionDays ||
          !draft.policy.activeSeconds ||
          !draft.policy.idleSeconds
        "
        >{{ t("savePolicy") }}</el-button
      >
      <el-button
        :disabled="busy"
        @click="
          draft = undefined;
          notice = '';
        "
        >{{ t("cancel") }}</el-button
      >
      <p v-if="notice" role="alert">{{ t(notice) }}</p>
    </form></EditSurface
  >
  <span v-if="!draft && notice" role="status">{{ t(notice) }}</span>
</template>
<style scoped>
form {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}
</style>
