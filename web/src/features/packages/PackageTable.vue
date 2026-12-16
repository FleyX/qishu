<script setup lang="ts">
import { ElCheckbox } from "element-plus";
import { useI18n } from "vue-i18n";
import type { paths } from "../../openapi";
type State =
  paths["/api/packages"]["get"]["responses"][200]["content"]["application/json"]["data"];
defineProps<{
  rows: NonNullable<State["report"]>["updates"];
  total: number;
  updates?: boolean;
  request: State["request"];
  installing: boolean;
}>();
const selected = defineModel<string[]>({ default: () => [] });
const { t, locale } = useI18n();
</script>
<template>
  <table class="q-table">
    <caption>
      {{
        t(updates ? "pkgList" : "pkgImpact")
      }}
      ({{
        total
      }})
    </caption>
    <thead>
      <tr>
        <th
          v-for="label in [
            'pkgName',
            'pkgVersion',
            'pkgDownload',
            'pkgSpace',
            'pkgKind',
          ]"
          :key="label"
        >
          {{ t(label) }}
        </th>
      </tr>
    </thead>
    <tbody>
      <tr v-for="row in rows" :key="row.name">
        <td>
          <ElCheckbox
            v-if="updates"
            :model-value="selected.includes(row.name)"
            @change="
              (checked) =>
                (selected = checked
                  ? [...selected, row.name]
                  : selected.filter((name) => name !== row.name))
            "
            :value="row.name"
            >{{ row.name }}</ElCheckbox><template v-else>{{
            row.name
          }}</template>
        </td>
        <td>{{ row.current || t("pkgNew") }} → {{ row.target || "—" }}</td>
        <td>{{ row.download.toLocaleString(locale) }}</td>
        <td>{{ row.space.toLocaleString(locale) }}</td>
        <td>
          {{ t("pkg_" + row.kind) }}
          <strong v-if="row.held">{{ t("pkgHeld") }}</strong>
          <strong v-if="!row.target">{{ t("pkgDelete") }}</strong>
          <strong v-if="row.downgrade">{{ t("pkgDown") }}</strong>
          <strong
            v-if="
              !updates &&
              (installing || request.action === 'selected') &&
              row.current &&
              row.target &&
              !row.downgrade &&
              !request.names.includes(row.name)
            "
            >{{ t(installing ? "installExtra" : "pkgExtra") }}</strong
          >
        </td>
      </tr>
    </tbody>
  </table>
</template>
<style scoped>
caption {
  font-weight: 600;
  text-align: left;
  padding: 9px 0;
}
table {
  margin-bottom: var(--q-gap);
}
strong {
  display: block;
  color: var(--el-color-danger);
}
:deep(.el-checkbox) {
  white-space: normal;
  height: auto;
}
</style>
