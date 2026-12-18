<script setup lang="ts">
import { useRouter } from "vue-router";
import { useQuery, useQueryClient, useMutation } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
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
defineProps<{ diagnostics?: boolean }>();
type Snapshot =
  paths["/api/environment"]["get"]["responses"][200]["content"]["application/json"]["data"];
const { t, locale } = useI18n();
const { t: label } = useI18n({ messages: softwareMessages });
const tab = ref("resources");
const router = useRouter();
const dependencies = {
  zfs: "zfsutils-linux",
  smb: "samba",
  nfs: "nfs-kernel-server",
  rclone: "rclone",
  smart: "smartmontools",
};
const install = useMutation({
  mutationFn: async (names: (keyof typeof dependencies)[]) => {
    const body: paths["/api/packages"]["post"]["requestBody"]["content"]["application/json"] =
      { action: "install", names };
    await request("packages", await write(body));
  },
  onSuccess: () => router.push("/packages"),
  retry: false,
});
const client = useQueryClient();
const session = client.getQueryData<{ role: string; observation?: boolean }>([
  "session",
]);
const queryKey = ["environment", session];
const states = ["ok", "missing", "broken", "unknown", "inactive"];
async function read(init: RequestInit) {
  const v = await request<Snapshot>("environment", init);
  if (
    !["mock", "native"].includes(v.mode) ||
    typeof v.system !== "string" ||
    v.privilege !== "ordinary" ||
    typeof v.stale !== "boolean" ||
    !Number.isSafeInteger(v.scannedAt) ||
    (v.helper !== undefined && typeof v.helper !== "boolean") ||
    typeof v.failed !== "boolean" ||
    !Array.isArray(v.software) ||
    v.software.some(
      (row) =>
        !row.name ||
        !["base", "optional"].includes(row.category) ||
        !states.includes(row.state) ||
        !Array.isArray(row.features) ||
        row.features.some((f) => typeof f !== "string") ||
        (row.checks !== undefined &&
          (!Array.isArray(row.checks) ||
            row.checks.some((c) => !states.includes(c.state) || !c.name))),
    ) ||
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
const expired = ref(true);
watch(
  data,
  (snapshot, _, cleanup) => {
    expired.value = !snapshot || snapshot.stale || snapshot.failed;
    if (!snapshot || expired.value) return;
    const remaining = snapshot.scannedAt + 300000 - Date.now();
    if (remaining <= 0) {
      expired.value = true;
      return;
    }
    const timer = setTimeout(
      () => {
        expired.value = true;
      },
      Math.min(remaining, 300000),
    );
    cleanup(() => clearTimeout(timer));
  },
  { immediate: true },
);
const canScan = computed(
  () =>
    !session?.observation &&
    session?.role !== "reader" &&
    data.value?.helper !== undefined &&
    !error.value,
);
const chosen = ref<(keyof typeof dependencies)[]>([]);
const toolsMissing = computed(() =>
  data.value?.software.some(
    (row) =>
      [
        "apt",
        "python3",
        "python3-minimal",
        "python3-apt",
        "dpkg",
        "sqv",
        "debian-archive-keyring",
      ].includes(row.name) && row.state !== "ok",
  ),
);
const eligible = computed(() => {
  const snapshot = data.value;
  const result = new Map<string, keyof typeof dependencies>();
  if (
    !canScan.value ||
    toolsMissing.value ||
    !snapshot?.helper ||
    snapshot.mode !== "native" ||
    snapshot.stale ||
    snapshot.failed ||
    expired.value
  )
    return result;
  if (
    snapshot.software.some(
      (row) => row.name === dependencies.smart && row.state === "missing",
    )
  )
    result.set(dependencies.smart, "smart");
  for (const row of snapshot.resources) {
    if (
      row.name === "timers" ||
      row.installed !== false ||
      row.state !== "missing" ||
      row.reason !== "absent"
    )
      continue;
    const name = dependencies[row.name];
    if (snapshot.software.some((s) => s.name === name && s.state === "missing"))
      result.set(name, row.name);
  }
  return result;
});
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
function preview(name: string) {
  const feature = eligible.value.get(name);
  if (feature) install.mutate([feature]);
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
