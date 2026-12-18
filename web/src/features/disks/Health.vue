<script setup lang="ts">
import { useI18n } from "vue-i18n";
import type { paths } from "../../openapi";
type Disk =
  paths["/api/disks"]["get"]["responses"][200]["content"]["application/json"]["data"]["items"][number];
defineProps<{ noRecord?: boolean; health: NonNullable<Disk["health"]> }>();
const { t, locale } = useI18n();
</script>
<template>
  <span
    >{{ t("power_" + health.power) }}
    <template v-if="health.powerAt">
      · {{ t("lastPowerSample") }}
      {{ new Date(health.powerAt).toLocaleString(locale) }}</template
    >
    · SMART
    {{ t("smart_" + (health.last?.state ?? (noRecord ? "none" : "unknown"))) }}
    ·
    {{
      health.last?.celsius === undefined
        ? t("unknown")
        : health.last.celsius + " °C"
    }}
    <template v-if="health.last">
      <template v-if="health.last.test">
        · {{ t("testReport") }} · {{ t("test_" + health.last.test.kind) }} ·
        {{ t("testState_" + health.last.test.state) }}
        <template v-if="health.last.test.progress !== undefined"
          >{{ health.last.test.progress }}%</template
        >
      </template>
      · {{ t("diskHistorical") }}
      {{ new Date(health.last.at).toLocaleString(locale) }}</template
    >
  </span>
</template>
