<script setup lang="ts">
import { useMutation } from "@tanstack/vue-query";
import { ref, watch } from "vue";
import { useDependencies } from "./dependencies";
import SoftwareList from "./SoftwareList.vue";
import { softwareMessages } from "./softwareMessages";
import "element-plus/theme-chalk/el-tabs.css";
import "element-plus/theme-chalk/el-checkbox.css";
import { ElCheckbox, ElButton, ElTabs, ElTabPane } from "element-plus";
import { useI18n } from "vue-i18n";
import { request } from "../../api";
import type { paths } from "../../openapi";
import { write, message } from "../auth/session";
import ResultList from "../../components/ResultList.vue";
const props = defineProps<{ diagnostics?: boolean; disconnected?: boolean }>();
const { t, locale } = useI18n();
const { t: label } = useI18n({ messages: softwareMessages });
const tab = ref("resources");
const {
  data,
  error,
  isPending,
  refetch,
  isFetching,
  install,
  expired,
  canScan,
  toolsMissing,
  eligible,
  preview,
  dependencies,
} = useDependencies(props);
const {
  mutate,
  data: submitted,
  isPending: scanning,
  error: failure,
  reset,
} = useMutation({
  mutationFn: async () => {
    type Accepted =
      paths["/api/environment"]["post"]["responses"][202]["content"]["application/json"]["data"];
    const v = await request<Accepted>("environment", await write({}));
    if (typeof v?.id !== "string" || !v.id) throw new Error();
    return v.id;
  },
});
const chosen = ref<(keyof typeof dependencies)[]>([]);
watch(eligible, () => {
  chosen.value = [];
});
function blocked(name: string) {
  if (!Object.values(dependencies).includes(name)) return t("installManual");
  if (!data.value?.helper) return t("install_helper");
  if (toolsMissing.value) return t("install_tools");
  return t("install_check");
}
function select(name: string, checked: boolean) {
  const feature = eligible.value.get(name);
  if (feature)
    chosen.value = checked
      ? [...chosen.value, feature]
      : chosen.value.filter((key) => key !== feature);
}
</script>
<template>
  <h1 v-if="diagnostics">{{ t("diagnostics") }}</h1>
  <slot :snapshot="error ? undefined : data" :failed="!!error" />
  <p
    :class="{ 'q-panel': diagnostics }"
    v-if="data && !error && !failure"
    role="status"
  >
    {{ t(data.mode) }} · {{ data.system }} · {{ t(data.privilege) }} ·
    {{ new Date(data.scannedAt).toLocaleString(locale) }}
    <strong v-if="expired">{{ t("expiredScan") }}</strong>
    <span v-if="data.helper !== undefined">
      · {{ t(data.helper ? "helperUp" : "helperDown") }}</span
    >
  </p>
  <p class="scan" v-if="submitted" role="status">
    {{ t("scanId") }} · {{ submitted }} ·
    <RouterLink to="/operations">{{ t("operations") }}</RouterLink>
  </p>
  <p role="alert" v-if="install.error.value">
    {{ t(message(install.error.value)) }}
  </p>
  <p role="alert" v-if="data?.failed && !error">{{ label("failedScan") }}</p>
  <ElTabs v-if="diagnostics" v-model="tab">
    <ElTabPane name="resources" :label="label('resourcesTab')" />
    <ElTabPane name="software" :label="label('software')" />
  </ElTabs>
  <div v-if="diagnostics" class="controls">
    <ElButton
      v-if="canScan"
      type="primary"
      :loading="scanning"
      :disabled="isFetching"
      @click="mutate()"
      >{{ t("rescan") }}</ElButton
    >
    <ElButton
      :disabled="scanning || isFetching"
      @click="
        reset();
        refetch();
      "
      >{{ t("refresh") }}</ElButton
    >
  </div>
  <template v-if="diagnostics && tab === 'software'">
    <p v-if="failure || error" role="alert">
      {{ t(message(failure || error)) }}
    </p>
    <p v-else-if="isPending || scanning" role="status">{{ t("fetching") }}</p>
    <template v-else-if="data">
      <div v-if="eligible.size">
        <ElButton @click="chosen = [...eligible.values()]">{{
          t("installAll")
        }}</ElButton>
        <ElButton
          type="primary"
          :disabled="!chosen.length || install.isPending.value || isFetching"
          @click="install.mutate(chosen)"
          >{{ t("package_install") }} ({{ chosen.length }})</ElButton
        >
        <p>{{ chosen.map((key) => dependencies[key]).join(", ") }}</p>
      </div>
      <SoftwareList
        :rows="data.software"
        :details="data.helper !== undefined"
        v-slot="{ row }"
      >
        <template v-if="eligible.has(row.name)">
          <ElCheckbox
            :model-value="chosen.some((key) => dependencies[key] === row.name)"
            @change="select(row.name, Boolean($event))"
            :value="eligible.get(row.name)"
            :aria-label="row.name"
          />
          <ElButton
            plain
            type="primary"
            :disabled="install.isPending.value || isFetching"
            @click="preview(row.name)"
            >{{ t("package_install") }}</ElButton
          >
        </template>
        <div v-else-if="canScan && row.state === 'missing'">
          {{ blocked(row.name) }}
        </div>
      </SoftwareList>
    </template>
  </template>
  <ResultList
    v-else
    :hide-refresh="diagnostics"
    :pending="isPending || scanning"
    :refreshing="scanning || isFetching"
    :error="failure || error"
    :empty="!data?.resources.length"
    @refresh="
      reset();
      refetch();
    "
  >
    <thead>
      <tr>
        <th v-for="key in ['resource', 'count', 'state', 'reason']" :key="key">
          {{ t(key) }}
        </th>
        <th v-if="diagnostics && data?.helper !== undefined">
          {{ t("dependency") }}
        </th>
      </tr>
    </thead>
    <tbody>
      <tr v-for="row in data?.resources" :key="row.name">
        <td>{{ t(row.name) }}</td>
        <td>{{ row.name === "rclone" ? "—" : (row.count ?? t("unknown")) }}</td>
        <td>
          <strong v-if="diagnostics" :class="row.state">{{
            t("scan_" + row.state)
          }}</strong><template v-else>{{ t("scan_" + row.state) }}</template>
        </td>
        <td>{{ t(row.reason) }}</td>
        <td v-if="diagnostics && data?.helper !== undefined">
          <code v-if="row.dependency">{{ row.dependency }} · </code>
          {{
            t(
              row.installed === undefined
                ? "unknown"
                : row.installed
                  ? "present"
                  : "scan_missing",
            )
          }}
          <ElButton
            type="primary"
            plain
            v-if="row.name !== 'timers' && eligible.has(dependencies[row.name])"
            :disabled="install.isPending.value || scanning || isFetching"
            @click="preview(dependencies[row.name])"
          >
            {{ t("package_install") }} · {{ dependencies[row.name] }}
          </ElButton>
        </td>
      </tr>
    </tbody>
  </ResultList>
</template>
<style scoped>
.controls {
  display: flex;
  justify-content: flex-end;
  margin-bottom: 12px;
}
h1 {
  font-size: 23px;
  margin: 0 0 var(--q-gap);
}
.scan {
  border-inline-start: 3px solid var(--el-color-primary);
  padding-inline: 12px;
  overflow-wrap: anywhere;
}
.manageable {
  color: var(--el-color-success);
}
.missing,
.unavailable,
.partial,
[role="alert"] {
  color: var(--el-color-warning);
}
td .el-button {
  display: block;
  margin-top: 6px;
}
</style>
