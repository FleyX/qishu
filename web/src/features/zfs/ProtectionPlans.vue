<script setup lang="ts">
import { useI18n } from "vue-i18n";
import type { paths } from "../../openapi";
type Plans =
  paths["/api/protection"]["get"]["responses"][200]["content"]["application/json"]["data"]["cloud"];
defineProps<{ plans: Plans; admin?: boolean }>();
const { t, locale, te } = useI18n();
function state(value: string) {
  if (value === "readFailed") return t("ioFailed");
  return t(te("task_" + value) ? "task_" + value : "unknown");
}
function date(ms: number) {
  return ms ? new Date(ms).toLocaleString(locale.value) : t("unknown");
}
</script>
<template>
  <article v-for="p in plans" :key="p.timer">
    <b>{{ t("poKind_" + p.kind) }} · {{ state(p.active) }}</b>
    <div>{{ t("taskBoot") }} · {{ state(p.boot) }}</div>
    <div>
      <RouterLink
        v-if="admin"
        :to="{ path: '/tasks', query: { timer: p.timer } }"
        >{{ p.timer }}</RouterLink><span v-else>{{ p.timer }}</span>
      {{ p.target }}
    </div>
    <div>{{ (p.rules ?? []).join(" · ") }}</div>
    <div>
      {{ t("poRun") }} · {{ date(p.at) }} ·
      {{
        t(
          p.result === "stopped"
            ? "runStopped"
            : ["success", "failed"].includes(p.result)
              ? p.result
              : "unknown",
        )
      }}
    </div>
    <div>{{ t("poSuccess") }} · {{ date(p.success) }}</div>
    <div v-if="p.match">{{ t("poMatch_" + p.match) }}</div>
    <div v-if="p.manualFailure">
      {{ t("poManual") }} · {{ date(p.manualFailure) }}
    </div>
    <strong v-if="p.partial">{{ t("poPartial") }}</strong>
  </article>
</template>
<style scoped>
article + article {
  margin-top: 12px;
}
</style>
