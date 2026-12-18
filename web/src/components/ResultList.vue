<script setup lang="ts">
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { message } from "../features/auth/session";
defineProps<{
  pending: boolean;
  error: unknown;
  empty: boolean;
  refreshing?: boolean;
  hideRefresh?: boolean;
}>();
defineEmits<{ refresh: [] }>();
const { t } = useI18n();
</script>
<template>
  <div v-if="!hideRefresh" class="actions">
    <slot name="actions" />
    <ElButton :disabled="refreshing" @click="$emit('refresh')">{{
      t("refresh")
    }}</ElButton>
  </div>
  <p v-if="pending" role="status">{{ t("fetching") }}</p>
  <p v-else-if="error" role="alert">{{ t(message(error)) }}</p>
  <p v-else-if="empty">{{ t("empty") }}</p>
  <table v-else class="q-table">
    <slot />
  </table>
</template>
<style scoped>
.actions {
  display: flex;
  justify-content: flex-end;
  margin-bottom: 16px;
}
</style>
