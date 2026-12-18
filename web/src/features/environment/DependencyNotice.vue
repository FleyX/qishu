<script setup lang="ts">
import { computed, watch } from "vue";
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { message } from "../auth/session";
import { useDependencies } from "./dependencies";
import { useQueryClient } from "@tanstack/vue-query";
import { pageFeatures, pageInventories } from "./impact";
import { softwareMessages } from "./softwareMessages";
const props = defineProps<{ path: string; disconnected?: boolean }>();
const { t } = useI18n({ messages: softwareMessages });
const { t: common } = useI18n({ useScope: "global" });
const {
  data,
  error,
  isPending,
  isFetching,
  refetch,
  expired,
  eligible,
  install,
  preview,
} = useDependencies(props);
const client = useQueryClient();
watch(data, (current, previous) => {
  if (
    !previous ||
    !current ||
    expired.value ||
    current.scannedAt === previous.scannedAt
  )
    return;
  for (const key of pageInventories[props.path] ?? [])
    void client.invalidateQueries({ queryKey: [key], type: "active" });
});
const rows = computed(() =>
  data.value?.software.flatMap((row) => {
    if (row.state === "ok") return [];
    const features = row.features.filter((key) =>
      pageFeatures[props.path]?.includes(key),
    );
    if (props.path === "/") {
      if (row.category !== "base" || row.state !== "missing" || expired.value)
        return [];
    } else if (!features.length) return [];
    return [{ ...row, features }];
  }),
);
</script>
<template>
  <section :aria-label="t('software')" aria-live="polite">
    <p v-if="isPending">{{ t("software") }} · {{ common("fetching") }}</p>
    <p v-else-if="error || !data?.software.length" role="alert">
      {{ t("software") }} ·
      {{ error ? common(message(error)) : t("unknownHint") }}
      <ElButton :loading="isFetching" @click="refetch()">{{
        common("refresh")
      }}</ElButton>
    </p>
    <template v-else>
      <p v-if="expired" role="alert">
        {{ data.failed ? t("failedScan") : common("expiredScan") }}
      </p>
      <p v-for="row in rows" :key="row.name" class="impact">
        <strong>{{ row.name }} · {{ t(row.state) }}</strong>
        · {{ row.features.map((key) => t("feature." + key)).join(" · ") }}
        <span v-if="row.name === 'smartmontools' && row.state === 'missing'">
          · {{ t("smartMissing") }}</span
        >
        · {{ t(row.state + "Hint") }}
        <ElButton
          v-if="eligible.has(row.name)"
          type="primary"
          plain
          :disabled="isFetching || install.isPending.value"
          @click="preview(row.name)"
          >{{ common("package_install") }} · {{ row.name }}</ElButton
        >
      </p>
      <p v-if="install.error.value" role="alert">
        {{ common(message(install.error.value)) }}
      </p>
    </template>
  </section>
</template>
<style scoped>
.impact,
[role="alert"] {
  border-inline-start: 3px solid var(--el-color-warning);
  padding-inline-start: 12px;
  overflow-wrap: anywhere;
}
</style>
