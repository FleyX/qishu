<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import ResourceList from "../../components/ResourceList.vue";
import type { paths } from "../../openapi";
import { softwareMessages } from "./softwareMessages";
type Row =
  paths["/api/environment"]["get"]["responses"][200]["content"]["application/json"]["data"]["software"][number];
defineProps<{ rows: Row[]; details: boolean }>();
const { t } = useI18n({ messages: softwareMessages });
const { t: common } = useI18n({ useScope: "global" });
const impact = (row: Row) =>
  row.features.map((key) => t("feature." + key)).join(" · ");
const filters = computed(() => [
  {
    key: "category",
    label: t("category"),
    options: ["base", "optional"].map((value) => ({ value, label: t(value) })),
    matches: (row: Row, value: string) => row.category === value,
  },
  {
    key: "state",
    label: common("state"),
    options: ["ok", "missing", "broken", "unknown", "inactive"].map(
      (value) => ({ value, label: t(value) }),
    ),
    matches: (row: Row, value: string) => row.state === value,
  },
]);
</script>
<template>
  <ResourceList
    :rows="rows"
    :search-text="
      (row) =>
        [row.name, impact(row), ...(row.checks?.map((c) => c.name) ?? [])].join(
          ' ',
        )
    "
    :filters="filters"
    v-slot="{ rows: visible }"
  >
    <table class="q-table">
      <thead>
        <tr>
          <th>{{ t("software") }}</th>
          <th>{{ t("category") }}</th>
          <th>{{ t("impact") }}</th>
          <th>{{ common("state") }}</th>
          <th v-if="details">{{ t("checks") }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="row in visible" :key="row.name">
          <td>
            <strong>{{ row.name }}</strong>
            <div v-if="details">
              {{ t("version") }} · {{ row.version || t("unknown") }}
            </div>
            <slot :row="row" />
          </td>
          <td>{{ t(row.category) }}</td>
          <td>{{ impact(row) }}</td>
          <td>
            <strong :class="row.state">{{ t(row.state) }}</strong>
          </td>
          <td v-if="details">
            <details>
              <summary>{{ t("checks") }} · {{ row.checks?.length }}</summary>
              <div v-for="c in row.checks" :key="c.kind + c.name">
                {{ t(c.kind) }} <code>{{ c.name }}</code> ·
                {{
                  t(
                    c.state === "missing" && c.kind !== "package"
                      ? "absentFile"
                      : c.state,
                  )
                }}
              </div>
            </details>
            <div v-if="row.state !== 'ok'">{{ t(row.state + "Hint") }}</div>
          </td>
        </tr>
      </tbody>
    </table>
  </ResourceList>
</template>
<style scoped>
td {
  overflow-wrap: anywhere;
  vertical-align: top;
  white-space: normal;
}
td:nth-child(3),
td:nth-child(5) {
  max-width: 25vw;
}
summary {
  cursor: pointer;
  color: var(--el-color-primary);
}
.ok {
  color: var(--el-color-success);
}
.broken,
.missing {
  color: var(--el-color-danger);
}
.unknown {
  color: var(--el-color-warning);
}
</style>
