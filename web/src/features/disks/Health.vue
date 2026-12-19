<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type { paths } from "../../openapi";
type Disk =
  paths["/api/disks"]["get"]["responses"][200]["content"]["application/json"]["data"]["items"][number];
const props = defineProps<{
  sample?: paths["/api/disks/check"]["post"]["responses"][200]["content"]["application/json"]["data"];
  noRecord?: boolean;
  health: NonNullable<Disk["health"]>;
}>();
const last = computed(() => props.sample?.reading ?? props.health.last);
const at = computed(() => props.sample?.power?.at ?? props.health.powerAt);
const { t, locale } = useI18n();
</script>
<template>
  <span
    >{{ t("power_" + (sample?.power?.mode ?? health.power)) }}
    <template v-if="at">
      · {{ t(sample?.power ? "diskBefore" : "lastPowerSample") }}
      {{ new Date(at).toLocaleString(locale) }}</template
    >
    · SMART
    {{ t("smart_" + (last?.state ?? (noRecord ? "none" : "unknown"))) }}
    ·
    {{ last?.celsius === undefined ? t("unknown") : last.celsius + " °C" }}
    <template v-if="last">
      <template v-if="last.test">
        · {{ t("testReport") }} · {{ t("test_" + last.test.kind) }} ·
        {{ t("testState_" + last.test.state) }}
        <template v-if="last.test.progress !== undefined"
          >{{ last.test.progress }}%</template
        >
      </template>
      · {{ t(sample?.reading ? "diskCurrent" : "diskHistorical") }}
      {{ new Date(last.at).toLocaleString(locale) }}</template
    >
  </span>
</template>
