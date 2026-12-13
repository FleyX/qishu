<script setup lang="ts">
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { message } from "../features/auth/session";
defineProps<{
  pending: boolean;
  error: unknown;
  empty: boolean;
  refreshing?: boolean;
}>();
defineEmits<{ refresh: [] }>();
const { t } = useI18n();
</script>
<template>
  <div class="actions">
    <slot name="actions" />
    <ElButton :disabled="refreshing" @click="$emit('refresh')">{{
      t("refresh")
    }}</ElButton>
  </div>
  <p v-if="pending" role="status">{{ t("fetching") }}</p>
  <p v-else-if="error" role="alert">{{ t(message(error)) }}</p>
  <p v-else-if="empty">{{ t("empty") }}</p>
  <table v-else>
    <slot />
  </table>
</template>
<style scoped>
.actions {
  display: flex;
  justify-content: flex-end;
  margin-bottom: 16px;
}
table {
  border-collapse: collapse;
  background: var(--el-bg-color);
  width: 100%;
}
:deep(th),
:deep(td) {
  text-align: left;
  border-bottom: 1px solid var(--el-border-color-lighter);
  padding: 12px;
  overflow-wrap: anywhere;
}
:deep(th) {
  color: var(--el-text-color-regular);
}
</style>
