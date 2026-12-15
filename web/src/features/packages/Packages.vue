<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useQuery, useMutation } from "@tanstack/vue-query";
import { ElButton, ElCheckbox, ElInput } from "element-plus";
import { useI18n } from "vue-i18n";
import type { paths } from "../../openapi";
import { request } from "../../api";
import { message, write } from "../auth/session";

type Endpoint = paths["/api/packages"];
type State =
  Endpoint["get"]["responses"][200]["content"]["application/json"]["data"];
type Input = Endpoint["post"]["requestBody"]["content"]["application/json"];
const { t, locale } = useI18n();
const password = ref(""),
  target = ref("");
const selected = ref<string[]>([]);
const { data, error, isPending, refetch } = useQuery({
  queryKey: ["packages"],
  retry: false,
  gcTime: 0,
  queryFn: ({ signal }) => request<State>("packages", { signal }),
  refetchInterval: (q) =>
    q.state.error
      ? false
      : q.state.data?.status === "running" ||
          q.state.data?.upgrade?.code === "running"
        ? 1500
        : 15000,
});
const {
  mutate,
  error: failure,
  isPending: submitting,
  reset,
} = useMutation({
  mutationFn: async (action: Input["action"] | "upgrade") => {
    if (action === "upgrade") {
      const body: paths["/api/packages/upgrade"]["post"]["requestBody"]["content"]["application/json"] =
        {
          id: data.value!.id,
          confirmed: true,
          target: target.value,
          password: password.value,
        };
      password.value = target.value = "";
      return request<State>("packages/upgrade", await write(body));
    }
    const body: Input = {
      action,
      names: action === "selected" ? selected.value : [],
    };
    return request<State>("packages", await write(body));
  },
  retry: false,
  onSettled: () => refetch(),
});
watch([() => data.value?.id, () => data.value?.target, error, failure], () => {
  selected.value = [];
  password.value = target.value = "";
});
const installing = computed(() => data.value?.request.action === "install");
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
const latest = computed(() =>
  error.value || failure.value ? undefined : data.value?.upgrade,
);
const running = computed(
  () =>
    submitting.value ||
    latest.value?.code === "running" ||
    data.value?.status === "running",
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
    <aside v-if="latest" aria-live="polite">
      <h3>
        {{
          latest.feature
            ? t("installLatest") + " · " + t("feature_" + latest.feature)
            : t("pkgLatest")
        }}
        ·
        {{
          latest.started ? new Date(latest.started).toLocaleString(locale) : "—"
        }}
      </h3>
      <p>
        {{
          latest.feature && latest.code === "success"
            ? t("installVerified")
            : t("upgrade_" + latest.code)
        }}
        {{ latest.reason ? t("reason_" + latest.reason) : "" }}
      </p>
      <p v-if="latest.feature && latest.code !== 'running'">
        {{ t("availability") }} ·
        {{ data?.availability ? t("scan_" + data.availability) : t("unknown") }}
        · {{ t("limit_" + latest.feature) }}
      </p>
      <p v-if="latest.recordedReboot">
        {{ t("pkgRecordedReboot") }} ·
        {{ t("reboot_" + latest.recordedReboot) }}
      </p>
      <p v-if="latest.reboot">
        {{ t("pkgCurrentReboot") }} · {{ t("reboot_" + latest.reboot) }}
      </p>
      <p v-if="latest.code !== 'running'">{{ t("pkgCompare") }}</p>
      <p v-if="!['success', 'running'].includes(latest.code)" role="alert">
        {{ t("pkgRecover") }}
      </p>
      <table v-if="latest.rows?.length">
        <thead>
          <tr>
            <th>{{ t("pkgName") }}</th>
            <th>{{ t("pkgActual") }}</th>
            <th>dpkg</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="item in latest.rows" :key="item.name">
            <td>{{ item.name }}</td>
            <td>{{ item.version || "—" }} / {{ item.target }}</td>
            <td>{{ item.status || "—" }}</td>
          </tr>
        </tbody>
      </table>
    </aside>
    <p v-if="failure || error" role="alert">
      {{
        t(
          message(failure || error) === "scan_busy"
            ? "pkgBusy"
            : message(failure || error),
        )
      }}
    </p>
    <p v-else-if="isPending || running" role="status">
      {{
        t(
          data?.request.action === "upgrade" || latest?.code === "running"
            ? "upgrade_running"
            : "pkgRunning",
        )
      }}
    </p>
    <template v-else-if="data?.request.action === 'upgrade'">
      <p v-if="!latest?.feature || latest.code !== data.status" role="status">
        {{ t("upgrade_" + data.status) }}
      </p>
    </template>
    <p v-else-if="data?.status === 'failed'" role="alert">
      {{
        t(
          installing
            ? "install_" + (data.installReason ?? "unknown")
            : "pkgFailed",
        )
      }}
    </p>
    <p v-else-if="!report || !data" role="status">{{ t("pkgUnknown") }}</p>
    <template v-else>
      <p>
        {{ new Date(data.updatedAt).toLocaleString(locale) }} ·
        {{ t("package_" + data.request.action) }}
        {{
          installing
            ? t("feature_" + data.request.names[0])
            : data.request.names.join(", ")
        }}
      </p>
      <p v-if="!installing && !report.updates.length">{{ t("pkgEmpty") }}</p>
      <template v-else>
        <template v-if="!installing"
          ><ElButton
            type="primary"
            :disabled="!selected.length"
            @click="mutate('selected')"
            >{{ t("package_selected") }} ({{ selected.length }})</ElButton
          >
          <ElButton @click="mutate('all')">{{
            t("package_all")
          }}</ElButton></template
        >
        <p v-else role="alert">{{ t("installRisk") }}</p>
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
                  <strong
                    v-if="
                      key === 'changes' &&
                      (installing || data.request.action === 'selected') &&
                      row.current &&
                      row.target &&
                      !row.downgrade &&
                      !data.request.names.includes(row.name)
                    "
                    >{{ t(installing ? "installExtra" : "pkgExtra") }}</strong
                  >
                </td>
              </tr>
            </tbody>
          </table>
        </template>
      </template>
      <form v-if="data.target" @submit.prevent="mutate('upgrade')">
        <p>{{ t("pkgConfirm") }}</p>
        <code>{{ data.target }}</code>
        <ElInput
          v-model="target"
          :aria-label="t('pkgTarget')"
          :placeholder="t('pkgTarget')"
          autocomplete="off"
        />
        <ElInput
          v-model="password"
          type="password"
          autocomplete="current-password"
          :aria-label="t('password')"
          :placeholder="t('password')"
        />
        <ElButton
          native-type="submit"
          type="danger"
          :disabled="target !== data.target || !password"
          >{{
            t(installing ? "package_install_confirm" : "package_upgrade")
          }}</ElButton
        >
      </form>
      <p v-else-if="changes.length" role="alert">{{ t("pkgDenied") }}</p>
    </template>
  </section>
</template>
<style scoped>
section {
  overflow-wrap: anywhere;
}
form {
  max-width: 760px;
  display: grid;
  gap: 12px;
  margin-top: 20px;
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
