<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type { paths } from "../../openapi";
import ProtectionPlans from "../zfs/ProtectionPlans.vue";
type Overview =
  paths["/api/protection"]["get"]["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ overview: Overview }>();
const { t, locale } = useI18n();
const latest = computed(
  () =>
    [...props.overview.cloud, ...props.overview.rows.flatMap((r) => r.plans)]
      .filter(
        (p) =>
          ["local", "push", "pull", "cloud"].includes(p.kind) && p.success > 0,
      )
      .sort((a, b) => b.success - a.success)[0],
);
</script>
<template>
  <p v-if="overview.partial" role="alert">{{ t("poPartial") }}</p>
  <p v-if="overview.skipped.length">
    {{ t("poSkip") }} · {{ overview.skipped.join(", ") }}
  </p>
  <p v-if="overview.failed.length">
    {{ t("snapshotFailed", { names: overview.failed.join(", ") }) }}
  </p>
  <p>
    {{ t("widgetBackup") }} ·
    <template v-if="latest"
      >{{ latest.timer }} ·
      {{ new Date(latest.success).toLocaleString(locale) }}</template
    ><template v-else>{{ t("unknown") }}</template>
  </p>
  <p
    v-if="!overview.partial && !overview.rows.length && !overview.cloud.length"
  >
    {{ t("empty") }}
  </p>
  <article v-for="row in overview.rows" :key="row.dataset">
    <strong>{{ row.dataset }} · {{ t("po_" + row.state) }}</strong>
    <div>
      {{ t("goal_snapshot") }} ·
      {{ row.latest || t(row.state === "unknown" ? "unknown" : "empty") }}
      <template v-if="row.created">{{
        new Date(row.created).toLocaleString(locale)
      }}</template>
    </div>
    <div
      v-for="check in row.checks.filter((c) => c.state !== 'disabled')"
      :key="check.kind"
    >
      {{ t("goal_" + check.kind) }} · {{ t("goal_" + check.state) }}
    </div>
    <ProtectionPlans :plans="row.plans" />
  </article>
  <ProtectionPlans :plans="overview.cloud" />
</template>
<style scoped>
article {
  margin-block: 12px;
}
</style>
