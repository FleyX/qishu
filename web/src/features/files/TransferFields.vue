<script setup lang="ts">
import { ElInput } from "element-plus";
import { useI18n } from "vue-i18n";
import { messages } from "./messages";
defineProps<{
  roots: { path: string; revision: string }[];
  disabled: boolean;
  moving: boolean;
}>();
const root = defineModel<string>("root");
const destination = defineModel<string>("destination");
const { t } = useI18n({ messages });
</script>
<template>
  <label
    >{{ t("destinationRoot") }}
    <select v-model="root" required :disabled="disabled">
      <option v-for="item in roots" :key="item.revision" :value="item.path">
        {{ item.path }}
      </option>
    </select>
  </label>
  <label
    >{{ t("destination")
    }}<ElInput v-model="destination" required :disabled="disabled"
  /></label>
  <p>{{ t("copyHint") }}</p>
  <p v-if="moving">{{ t("moveHint") }}</p>
</template>
<style scoped>
select {
  display: block;
  width: 100%;
  padding: 6px;
  background: var(--el-fill-color-blank);
  color: var(--el-text-color-primary);
  border: 1px solid var(--el-border-color);
  border-radius: var(--el-border-radius-base);
}
label {
  display: block;
  margin-bottom: 12px;
}
</style>
