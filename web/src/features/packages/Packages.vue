<script setup lang="ts">
import "element-plus/theme-chalk/el-checkbox.css";
import "element-plus/theme-chalk/el-input.css";
import PackageTable from "./PackageTable.vue";
import ResourceList from "../../components/ResourceList.vue";
import { computed, ref, watch } from "vue";
import { useQuery, useMutation } from "@tanstack/vue-query";
import { ElCheckbox, ElButton, ElInput } from "element-plus";
import { useI18n } from "vue-i18n";
import type { paths } from "../../openapi";
import {
  useInstallationTracking,
  type PackageState as State,
} from "./installation";
import { softwareMessages } from "../environment/softwareMessages";
import { ApiError, request } from "../../api";
import { message, write } from "../auth/session";

type Endpoint = paths["/api/packages"];
const track = useInstallationTracking();
type Input = Endpoint["post"]["requestBody"]["content"]["application/json"];
const { t, locale } = useI18n();
const { t: software } = useI18n({ messages: softwareMessages });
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
      ? q.state.error instanceof ApiError && !q.state.error.status
        ? 3000
        : false
      : q.state.data?.status === "running" ||
          q.state.data?.upgrade?.code === "running"
        ? 1500
        : 15000,
});
watch(
  data,
  (state) => {
    if (state) track(state);
  },
  { immediate: true },
);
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
    if (action === "cancel") password.value = target.value = "";
    const body: Input = {
      action,
      names:
        action === "cancel"
          ? [data.value!.id]
          : action === "selected" || action === "install"
            ? selected.value
            : [],
    };
    return request<State>("packages", await write(body));
  },
  retry: false,
  onSuccess: (state, action) => {
    if (action === "upgrade") track(state);
  },
  onSettled: () => refetch(),
});
// 确认请求断线时只读回查，不重复提交。重新获得状态后解除网络错误遮挡。
watch([failure, error, data], () => {
  if (
    failure.value instanceof ApiError &&
    !failure.value.status &&
    !error.value &&
    (data.value?.request.action === "upgrade" ||
      (data.value?.upgrade?.feature && !data.value?.request.action))
  )
    reset();
});
watch([() => data.value?.id, () => data.value?.target, error, failure], () => {
  selected.value =
    data.value?.request.action === "install"
      ? [...data.value.request.names]
      : [];
  password.value = target.value = "";
});
const featureNames = (names: string[]) =>
  names.map((name) => t("feature_" + name)).join(", ");
const installing = computed(() => data.value?.request.action === "install");
const report = computed(() =>
  data.value?.status === "success" ? data.value.report : undefined,
);
type Package = NonNullable<State["report"]>["updates"][number];
const packageText = (row: Package) =>
  [row.name, row.current, row.target].join(" ");
const filters = computed(() => [
  {
    key: "kind",
    label: t("pkgKind"),
    options: ["security", "regular", "unknown"].map((value) => ({
      value,
      label: t("pkg_" + value),
    })),
    matches: (row: Package, value: string) => row.kind === value,
  },
]);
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
const remaining = computed(
  () =>
    data.value?.reviews
      ?.filter((row) => row.eligible)
      .map((row) => row.feature) ?? [],
);
function previewRemaining() {
  selected.value = [...remaining.value];
  mutate("install");
}
function outcome(
  item: NonNullable<NonNullable<State["upgrade"]>["rows"]>[number],
) {
  if (item.status === "absent") return "installFailed";
  if (!item.version || !item.status || !item.target) return "installUnknown";
  return item.status === "install ok installed" && item.version === item.target
    ? "installSuccess"
    : "installFailed";
}
const running = computed(
  () =>
    submitting.value ||
    latest.value?.code === "running" ||
    data.value?.status === "running",
);
</script>
<template>
  <h1>{{ t("packages") }}</h1>
  <section>
    <p>{{ t("pkgIntro") }}</p>
    <ElButton
      type="primary"
      :disabled="running || isPending"
      @click="mutate('refresh')"
      >{{ t("package_refresh") }}</ElButton
    >
    <ElButton
      @click="
        reset();
        refetch();
      "
      >{{ t("refresh") }}</ElButton
    >
    <p
      v-if="
        data?.request.action === 'upgrade' &&
        data.request.names?.length &&
        !error &&
        !failure
      "
    >
      {{ t("package_install_confirm") }} ·
      {{ featureNames(data.request.names) }} · <code>{{ data.id }}</code>
    </p>
    <aside v-if="latest" aria-live="polite">
      <h3>
        {{
          latest.feature
            ? t("installLatest") +
              " · " +
              featureNames(latest.feature.split(","))
            : t("pkgLatest")
        }}
        ·
        {{
          latest.started ? new Date(latest.started).toLocaleString(locale) : "—"
        }}
      </h3>
      <code v-if="latest.feature && latest.id">{{ latest.id }}</code>
      <p>
        {{
          latest.feature && latest.code === "success"
            ? t("installVerified")
            : t("upgrade_" + latest.code)
        }}
        {{ latest.reason ? t("reason_" + latest.reason) : "" }}
        <progress
          v-if="latest.feature && latest.code === 'running'"
          :aria-label="t('installLatest')"
          :value="
            latest.reason === 'configure'
              ? 3
              : latest.reason === 'download'
                ? 2
                : 1
          "
          max="3"
        />
      </p>
      <template v-if="latest.feature && latest.code !== 'running'">
        <h4>{{ t("availability") }}</h4>
        <p v-if="!data?.reviews?.length && !data?.availability" role="alert">
          {{ t("installRescan") }}
        </p>
        <p v-for="row in data?.reviews" :key="row.feature">
          <strong>{{ t("feature_" + row.feature) }}</strong> ·
          {{ software("checks") }} · {{ software(row.software) }}
          <span v-if="row.resource"> · {{ t("scan_" + row.resource) }}</span>
          · {{ t("limit_" + row.feature) }}
        </p>
        <p v-if="!data?.reviews?.length && data?.availability">
          {{ t("scan_" + data.availability) }} ·
          {{ t("limit_" + latest.feature) }}
        </p>
        <ElButton
          v-if="remaining.length && !running && !data?.target && !installing"
          @click="previewRemaining"
        >
          {{ t("installRemaining") }} · {{ featureNames(remaining) }}
        </ElButton>
      </template>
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
      <table class="q-table" v-if="latest.rows?.length">
        <thead>
          <tr>
            <th>{{ t("pkgName") }}</th>
            <th>{{ t("pkgActual") }}</th>
            <th>dpkg</th>
            <th v-if="latest.feature">{{ t("installOutcome") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="item in latest.rows" :key="item.name">
            <td>{{ item.name }}</td>
            <td>{{ item.version || "—" }} / {{ item.target }}</td>
            <td>{{ item.status || "—" }}</td>
            <td v-if="latest.feature">
              {{ latest.code === "running" ? "—" : t(outcome(item)) }}
            </td>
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
      <span v-if="installing">{{ featureNames(data.request.names) }} · </span>
      {{
        t(
          installing
            ? "install_" + (data.installReason ?? "unknown")
            : "pkgFailed",
        )
      }}
      <span v-if="data.installConflict">
        · {{ data.installConflict.join(" / ") }}</span
      >
    </p>
    <p v-else-if="!report || !data" role="status">{{ t("pkgUnknown") }}</p>
    <template v-else>
      <p>
        {{ new Date(data.updatedAt).toLocaleString(locale) }} ·
        {{ t("package_" + data.request.action) }}
        {{
          installing
            ? featureNames(data.request.names)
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
            {{ t(installing ? "installUnits" : "pkgUnits") }} ·
            {{ report.services.join(", ") }}
          </p>
          <p v-if="kernel" role="alert">{{ t("pkgKernel") }}</p>
          <p>
            {{ t("pkgDownload") }}
            {{ totals.download.toLocaleString(locale) }} · {{ t("pkgSpace") }}
            {{ totals.space.toLocaleString(locale) }}
          </p>
        </template>
        <!-- 确认范围保持完整，只有候选更新允许筛选。 -->
        <PackageTable
          v-if="changes.length"
          :rows="changes"
          :total="changes.length"
          :request="data.request"
          :installing="installing"
        />
        <ResourceList
          v-if="report.updates.length"
          :rows="report.updates"
          :page-size="report.updates.length"
          :search-text="packageText"
          :filters="filters"
          @update:criteria="selected = []"
          v-slot="{ rows }"
        >
          <PackageTable
            updates
            v-model="selected"
            :rows="rows"
            :total="report.updates.length"
            :request="data.request"
            :installing="installing"
          />
        </ResourceList>
      </template>
      <form
        class="q-panel q-form"
        v-if="data.target"
        @submit.prevent="mutate('upgrade')"
      >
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
        <ElButton
          v-if="installing"
          native-type="button"
          @click="mutate('cancel')"
          >{{ t("cancel") }}</ElButton
        >
      </form>
      <p v-else-if="changes.length" role="alert">{{ t("pkgDenied") }}</p>
    </template>
    <div v-if="data && installing && !running && !error && !data.target">
      <p>{{ t("installRetry") }}</p>
      <ElCheckbox
        v-for="name in data.request.names"
        :key="name"
        :model-value="selected.includes(name)"
        @change="
          selected = $event
            ? [...selected, name]
            : selected.filter((key) => key !== name)
        "
        :value="name"
        >{{ t("feature_" + name) }}</ElCheckbox
      >
      <ElButton :disabled="!selected.length" @click="mutate('install')">{{
        t("package_install")
      }}</ElButton>
    </div>
  </section>
</template>
<style scoped>
h1 {
  font-size: 23px;
  margin: 0 0 var(--q-gap);
}
section {
  overflow-wrap: anywhere;
}
form,
aside,
.resource-list {
  margin-top: var(--q-gap);
}
[role="alert"] {
  color: var(--el-color-warning);
  font-weight: 600;
}
code {
  background: var(--q-soft);
  padding: 10px;
}
</style>
