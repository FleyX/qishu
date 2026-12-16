<script setup lang="ts">
import { useRouter } from "vue-router";
import { useQuery, useQueryClient, useMutation } from "@tanstack/vue-query";
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { request } from "../../api";
import type { paths } from "../../openapi";
import { write, message } from "../auth/session";
import ResultList from "../../components/ResultList.vue";
defineProps<{ diagnostics?: boolean }>();
type Snapshot =
  paths["/api/environment"]["get"]["responses"][200]["content"]["application/json"]["data"];
const { t, locale } = useI18n();
const router = useRouter();
const dependencies = {
  zfs: "zfsutils-linux",
  smb: "samba",
  nfs: "nfs-kernel-server",
  rclone: "rclone",
};
const install = useMutation({
  mutationFn: async (feature: keyof typeof dependencies) => {
    const body: paths["/api/packages"]["post"]["requestBody"]["content"]["application/json"] =
      { action: "install", names: [feature] };
    await request("packages", await write(body));
  },
  onSuccess: () => router.push("/packages"),
  retry: false,
});
const client = useQueryClient();
const queryKey = ["environment", client.getQueryData(["session"])];
async function read(init: RequestInit) {
  const v = await request<Snapshot>("environment", init);
  if (
    !["mock", "native"].includes(v.mode) ||
    typeof v.system !== "string" ||
    v.privilege !== "ordinary" ||
    typeof v.stale !== "boolean" ||
    !Number.isSafeInteger(v.scannedAt) ||
    (v.helper !== undefined && typeof v.helper !== "boolean") ||
    !Array.isArray(v.resources) ||
    v.resources.some(
      (r) =>
        !["zfs", "smb", "nfs", "rclone", "timers"].includes(r.name) ||
        ![
          "manageable",
          "partial",
          "readonly",
          "unavailable",
          "missing",
        ].includes(r.state) ||
        ![
          "observed",
          "incomplete",
          "unreadable",
          "absent",
          "simulated",
        ].includes(r.reason) ||
        (r.count !== undefined &&
          (!Number.isSafeInteger(r.count) || r.count < 0)) ||
        (r.dependency !== undefined && typeof r.dependency !== "string") ||
        (r.installed !== undefined && typeof r.installed !== "boolean"),
    )
  )
    throw new Error();
  return v;
}
const { data, error, isPending, refetch, isFetching } = useQuery({
  queryKey,
  gcTime: 0,
  retry: false,
  queryFn: ({ signal }) => read({ signal }),
});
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
    <strong v-if="data.stale">{{ t("expiredScan") }}</strong>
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
  <ResultList
    :pending="isPending || scanning"
    :refreshing="scanning || isFetching"
    :error="failure || error"
    :empty="!data?.resources.length"
    @refresh="
      reset();
      refetch();
    "
  >
    <template #actions
      ><ElButton
        v-if="diagnostics"
        type="primary"
        :loading="scanning"
        :disabled="isFetching"
        @click="mutate()"
        >{{ t("rescan") }}</ElButton
      ></template
    >
    <thead>
      <tr>
        <th v-for="key in ['resource', 'count', 'state', 'reason']" :key="key">
          {{ t(key) }}
        </th>
        <th v-if="diagnostics">{{ t("dependency") }}</th>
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
        <td v-if="diagnostics">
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
            v-if="
              row.name !== 'timers' &&
              data?.mode === 'native' &&
              data.helper &&
              !data.stale &&
              row.installed === false &&
              row.state === 'missing' &&
              row.reason === 'absent'
            "
            :disabled="install.isPending.value || scanning || isFetching"
            @click="install.mutate(row.name)"
          >
            {{ t("package_install") }} · {{ dependencies[row.name] }}
          </ElButton>
        </td>
      </tr>
    </tbody>
  </ResultList>
</template>
<style scoped>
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
