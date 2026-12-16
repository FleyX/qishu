<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type { paths } from "../../openapi";
import { messages } from "./messages";
import ProtectionPlans from "../zfs/ProtectionPlans.vue";
type Overview =
  paths["/api/protection"]["get"]["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ overview: Overview }>();
const { t, locale } = useI18n();
const { t: label } = useI18n({ messages });
const plans = computed(() =>
  [
    ...props.overview.cloud,
    ...props.overview.rows.flatMap((r) => r.plans),
  ].sort((a, b) => b.at - a.at),
);
const latest = computed(
  () =>
    plans.value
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

  <RouterLink
    v-for="p in plans.slice(0, 4)"
    :key="p.timer"
    :to="{ path: '/tasks', query: { timer: p.timer } }"
    :class="{ failed: p.result === 'failed' }"
    ><span>{{ t("poKind_" + p.kind) }} · {{ p.timer }}</span
    ><span
      >{{ p.at ? new Date(p.at).toLocaleString(locale) : t("unknown") }} ·
      {{
        t(
          p.result === "stopped"
            ? "runStopped"
            : ["success", "failed"].includes(p.result)
              ? p.result
              : "unknown",
        )
      }}</span
    ></RouterLink
  >
  <p
    v-if="!overview.partial && !overview.rows.length && !overview.cloud.length"
  >
    {{ t("empty") }}
  </p>
  <small>{{ label("unverified") }}</small>
  <details v-if="overview.rows.length || overview.cloud.length">
    <summary>{{ t("widgetBackup") }}</summary>
    <p>
      <template v-if="latest"
        >{{ latest.timer }} ·
        {{ new Date(latest.success).toLocaleString(locale) }}</template
      ><template v-else>{{ t("unknown") }}</template>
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
  </details>
</template>
<style scoped>
article {
  margin-block: 12px;
}

a {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 10px;
  border-bottom: 1px solid var(--el-border-color);
  padding-block: 7px;
  font-size: 13px;
  text-decoration: none;
  color: var(--el-text-color-primary);
}
a:hover {
  text-decoration: underline;
}
a span + span {
  text-align: end;
}
.failed {
  color: var(--el-color-danger);
}
small,
summary {
  display: block;
  margin-top: 7px;
  color: var(--el-text-color-regular);
  font-size: 12px;
}
summary {
  display: list-item;
  cursor: pointer;
}
</style>
