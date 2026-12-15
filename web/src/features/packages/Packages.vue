<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useQuery, useMutation } from "@tanstack/vue-query";
import { ElButton, ElCheckbox } from "element-plus";
import { useI18n } from "vue-i18n";
import type { paths } from "../../openapi";
import { request } from "../../api";
import { message, write } from "../auth/session";

type Endpoint = paths["/api/packages"];
type State =
  Endpoint["get"]["responses"][200]["content"]["application/json"]["data"];
type Input = Endpoint["post"]["requestBody"]["content"]["application/json"];
const { t, locale } = useI18n();
const selected = ref<string[]>([]);
const { data, error, isPending, refetch } = useQuery({
  queryKey: ["packages"],
  retry: false,
  gcTime: 0,
  queryFn: ({ signal }) => request<State>("packages", { signal }),
  refetchInterval: (q) =>
    q.state.error ? false : q.state.data?.status === "running" ? 1500 : 15000,
});
const {
  mutate,
  error: failure,
  isPending: submitting,
  reset,
} = useMutation({
  mutationFn: async (action: Input["action"]) => {
    const body: Input = {
      action,
      names: action === "selected" ? selected.value : [],
    };
    return request<State>("packages", await write(body));
  },
  retry: false,
  onSettled: () => refetch(),
});
watch(
  () => data.value?.id,
  () => {
    selected.value = [];
  },
);
const report = computed(() =>
  data.value?.status === "success" ? data.value.report : undefined,
);
const changes = computed(() => report.value?.changes ?? []);
const kernel = computed(() =>
  changes.value.some((row) =>
    /^linux-(image|headers|modules|base|kbuild)|^zfs-dkms/.test(row.name),
  ),
);
const totals = computed(() =>
  changes.value.reduce(
    (sum, row) => ({
      download: sum.download + row.download,
      space: sum.space + row.space,
    }),
    { download: 0, space: 0 },
  ),
);
const running = computed(
  () => submitting.value || data.value?.status === "running",
);
</script>
<template>
  <section>
    <p>{{ t("pkgIntro") }}</p>
    <ElButton :disabled="running || isPending" @click="mutate('refresh')">{{
      t("package_refresh")
    }}</ElButton>
    <ElButton
      @click="
        reset();
        refetch();
      "
      >{{ t("refresh") }}</ElButton
    >
    <p v-if="failure || error" role="alert">
      {{
        t(
          message(failure || error) === "scan_busy"
            ? "pkgBusy"
            : message(failure || error),
        )
      }}
    </p>
    <p v-else-if="isPending || running" role="status">{{ t("pkgRunning") }}</p>
    <p v-else-if="data?.status === 'failed'" role="alert">
      {{ t("pkgFailed") }}
    </p>
    <p v-else-if="!report || !data" role="status">{{ t("pkgUnknown") }}</p>
    <template v-else>
      <p>
        {{ new Date(data.updatedAt).toLocaleString(locale) }} ·
        {{ t("package_" + data.request.action) }}
        {{ data.request.names.join(", ") }}
      </p>
      <p v-if="!report.updates.length">{{ t("pkgEmpty") }}</p>
      <template v-else>
        <ElButton
          type="primary"
          :disabled="!selected.length"
          @click="mutate('selected')"
          >{{ t("package_selected") }} ({{ selected.length }})</ElButton
        >
        <ElButton @click="mutate('all')">{{ t("package_all") }}</ElButton>
        <template v-if="changes.length">
          <p role="alert">{{ t("pkgService") }}</p>
          <p v-if="report.services.length">
            {{ t("pkgUnits") }} · {{ report.services.join(", ") }}
          </p>
          <p v-if="kernel" role="alert">{{ t("pkgKernel") }}</p>
          <p>
            {{ t("pkgDownload") }}
            {{ totals.download.toLocaleString(locale) }} · {{ t("pkgSpace") }}
            {{ totals.space.toLocaleString(locale) }}
          </p>
        </template>
        <template v-for="key in ['changes', 'updates'] as const" :key="key">
          <table v-if="report[key].length">
            <caption>
              {{
                t(key === "updates" ? "pkgList" : "pkgImpact")
              }}
              ({{
                report[key].length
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
              <tr v-for="row in report[key]" :key="row.name">
                <td>
                  <ElCheckbox
                    v-if="key === 'updates'"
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
                <td>
                  {{ row.current || t("pkgNew") }} → {{ row.target || "—" }}
                </td>
                <td>{{ row.download.toLocaleString(locale) }}</td>
                <td>{{ row.space.toLocaleString(locale) }}</td>
                <td>
                  {{ t("pkg_" + row.kind) }}
                  <strong v-if="row.held">{{ t("pkgHeld") }}</strong>
                  <strong v-if="!row.target">{{ t("pkgDelete") }}</strong>
                  <strong v-if="row.downgrade">{{ t("pkgDown") }}</strong>
                </td>
              </tr>
            </tbody>
          </table>
        </template>
      </template>
    </template>
  </section>
</template>
<style scoped>
section {
  overflow-wrap: anywhere;
}
table {
  border-collapse: collapse;
  width: 100%;
  margin-top: 20px;
}
caption,
th,
td {
  text-align: left;
  padding: 8px;
  border-bottom: 1px solid var(--el-border-color);
}
caption {
  font-weight: 600;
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
