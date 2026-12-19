<script setup lang="ts">
import SmartResults from "./SmartResults.vue";
import SmartPlans from "./SmartPlans.vue";
import Initialize from "./Initialize.vue";
import Check from "./Check.vue";
import { useSnapshot } from "../environment/dependencies";
import { useDiskSamples } from "./useDiskSamples";
import Health from "./Health.vue";
import Mounts from "./Mounts.vue";
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import ResourceList, {
  type ListCriteria,
} from "../../components/ResourceList.vue";
import { diskMessages } from "./diskMessages";
import "element-plus/theme-chalk/el-drawer.css";
import "element-plus/theme-chalk/el-overlay.css";
import { ElButton, ElDrawer } from "element-plus";
import { useI18n } from "vue-i18n";
import { useQuery } from "@tanstack/vue-query";
import { request, ApiError } from "../../api";
import type { paths } from "../../openapi";
type Inventory =
  paths["/api/disks"]["get"]["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ admin: boolean }>();
const tab = ref<"list" | "plans" | "history">("list");
const route = useRoute();
const { t, locale } = useI18n();
const { data, error, isFetching, refetch } = useQuery({
  // 会话身份变更时由 App 重建页面。事件流短暂断开只撤下管理权限，不应重新读盘。
  queryKey: ["disks"],
  retry: false,
  networkMode: "always",
  refetchOnReconnect: false,
  refetchOnWindowFocus: false,
  gcTime: 0,
  queryFn: async ({ signal }) => {
    const v = await request<Inventory>("disks", { signal });
    if (
      !Array.isArray(v.items) ||
      typeof v.partial !== "boolean" ||
      !["native", "mock"].includes(v.mode)
    )
      throw new Error();
    return v;
  },
});
const { refresh, pending, sample, reading, denied } = useDiskSamples(
  () => props.admin,
  () => isFetching.value,
  () => refetch({ cancelRefetch: false }),
);
const removed = ref<string[]>([]);
const unverified = ref<string[]>([]);
watch(data, (next, old) => {
  removed.value = [];
  unverified.value = [];
  if (!next || !old) return;
  const byName = new Map(next.items.map((d) => [d.name, d]));
  const fingerprints = new Set(next.items.map((d) => d.fingerprint));
  for (const previous of old.items) {
    if (previous.fingerprint && fingerprints.has(previous.fingerprint))
      continue;
    const current = byName.get(previous.name);
    if (!current) {
      (next.partial ? unverified : removed).value.push(previous.name);
    } else if (previous.fingerprint && current.fingerprint) {
      removed.value.push(previous.name);
    } else if (props.admin && (previous.identity || current.identity)) {
      unverified.value.push(previous.name);
    }
  }
});
const failure = computed(() => {
  const e = error.value;
  if (e instanceof ApiError) {
    if (e.status === 401) return "unauthorized";
    if (e.status === 403) return "forbidden";
    if (e.status === 404) return "not_found";
    if (e.status === 0) return "offline";
  }
  return "diskError";
});
type Disk = Inventory["items"][number];
const { t: label } = useI18n({ messages: diskMessages });
const router = useRouter();
const size = 50;
const criteria = ref<ListCriteria>({});
watch(
  () => route.query.page,
  (page) => {
    criteria.value = {
      ...criteria.value,
      page: Math.max(1, Math.floor(Number(page) || 1)),
    };
  },
  { immediate: true },
);
function update(next: ListCriteria) {
  criteria.value = next;
  const page = next.page && next.page > 1 ? String(next.page) : undefined;
  if (route.query.page !== page)
    void router.replace({ query: { ...route.query, page } });
}
const key = (item: Disk) => item.fingerprint || item.name;
const selected = ref("");
const open = ref(false);
const disk = computed(() =>
  !denied.value && !error.value && selected.value
    ? data.value?.items.find((item) => key(item) === selected.value)
    : undefined,
);
function show(item: Disk) {
  selected.value = key(item);
  open.value = true;
}
watch(disk, (item) => {
  if (!item) {
    open.value = false;
    selected.value = "";
  }
});
watch(
  () => props.admin,
  () => {
    open.value = false;
    selected.value = "";
    criteria.value = {};
  },
);
const missing = ref(false);
const inventory = ref<HTMLElement>();
const check = ref<InstanceType<typeof Check>>();
const init = ref<InstanceType<typeof Initialize>>();
function beforeClose(done: () => void) {
  if (!check.value?.busy && !init.value?.busy) done();
}
// 概览只传设备名，首次读到清单时定位。后续刷新不能按同名自动打开替换盘。
const requested = ref("");
watch(
  () => route.query.device,
  (device) => {
    requested.value = typeof device === "string" ? device : "";
    missing.value = false;
  },
  { immediate: true },
);
watch(
  [requested, data],
  ([name, list]) => {
    if (!name || !list || error.value) return;
    const index = list.items.findIndex((item) => item.name === name);
    requested.value = "";
    missing.value = index < 0;
    if (index < 0) return;
    criteria.value = { page: Math.floor(index / size) + 1 };
    show(list.items[index]);
  },
  { immediate: true },
);
function closed() {
  const active = disk.value;
  if (active)
    Array.from(
      inventory.value?.querySelectorAll<HTMLButtonElement>(
        "[data-search-target]",
      ) ?? [],
    )
      .find((button) => button.dataset.searchTarget === active.name)
      ?.focus();
  selected.value = "";
  if (route.query.device) {
    const query = { ...route.query };
    delete query.device;
    void router.replace({
      query: {
        ...query,
        page:
          criteria.value.page && criteria.value.page > 1
            ? String(criteria.value.page)
            : undefined,
      },
    });
  }
}
const manageable = computed(
  () =>
    props.admin &&
    !denied.value &&
    !error.value &&
    data.value?.mode === "native",
);
watch(
  manageable,
  (ok) => {
    if (!ok) tab.value = "list";
  },
  { flush: "sync" },
);
const canCheck = computed(
  () =>
    manageable.value &&
    disk.value?.identity === "known" &&
    disk.value.fingerprint &&
    disk.value.state === "online",
);
const canInit = computed(
  () =>
    canCheck.value &&
    !data.value?.partial &&
    disk.value?.nodes.length &&
    disk.value.nodes.every(
      (n) => n.kind !== "logical" && n.mounts?.length === 0,
    ),
);
const snapshot = useSnapshot(true);
const smartTool = computed(() =>
  snapshot.error.value || snapshot.expired.value
    ? undefined
    : snapshot.data.value?.software.find((row) => row.name === "smartmontools")
        ?.state,
);
function smartState(item: Disk) {
  return (
    reading(item)?.state ??
    (!sample(item) &&
    smartTool.value === "ok" &&
    item.state === "online" &&
    item.health &&
    item.health.power !== "failed"
      ? "none"
      : "unknown")
  );
}
const hot = (item: Disk) => (reading(item)?.celsius ?? -Infinity) >= 50;
const state = (value: string) =>
  t(value === "unknown" ? "unknown" : "disk_" + value);
const filters = computed(() => [
  {
    key: "state",
    label: t("status"),
    options: [
      { value: "hot", label: label("hot") },
      ...["online", "offline", "changed", "unknown"].map((value) => ({
        value,
        label: state(value),
      })),
    ],
    matches: (item: Disk, value: string) =>
      value === "hot" ? hot(item) : item.state === value,
  },
  {
    key: "smart",
    label: "SMART",
    options: ["good", "bad", "unsupported", "none", "unknown"].map((value) => ({
      value,
      label: t("smart_" + value),
    })),
    matches: (item: Disk, value: string) => smartState(item) === value,
  },
]);
const sorts = computed(() =>
  [1, -1].map((direction) => ({
    key: direction === 1 ? "asc" : "desc",
    label: label("temp") + (direction === 1 ? " ↑" : " ↓"),
    compare: (a: Disk, b: Disk) => {
      const x = reading(a)?.celsius,
        y = reading(b)?.celsius;
      if (x === undefined || y === undefined)
        return Number(x === undefined) - Number(y === undefined);
      return (x - y) * direction;
    },
  })),
);
function search(item: Disk) {
  return [item.name, item.model, props.admin ? item.fingerprint : ""].join(" ");
}
function capacity(n?: number) {
  if (n === undefined) return t("unknown");
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return (
    n.toLocaleString(locale.value, { maximumFractionDigits: 2 }) +
    " " +
    units[i]
  );
}
</script>
<template>
  <section :aria-busy="isFetching" class="inventory" ref="inventory">
    <nav v-if="manageable">
      <ElButton :aria-pressed="tab === 'list'" @click="tab = 'list'">{{
        label("diskList")
      }}</ElButton><ElButton
        :aria-pressed="tab === 'plans'"
        @click="tab = 'plans'"
        >{{ label("plans") }}</ElButton
      >
      <ElButton :aria-pressed="tab === 'history'" @click="tab = 'history'">{{
        label("history")
      }}</ElButton>
    </nav>
    <SmartResults
      v-if="tab === 'history' && manageable"
      @denied="denied = true"
    />
    <SmartPlans
      v-else-if="tab === 'plans' && manageable && data"
      :disks="data.items"
      @denied="denied = true"
    />
    <ResourceList
      v-else
      :criteria="criteria"
      @update:criteria="update"
      :rows="denied ? [] : (data?.items ?? [])"
      :search-target="(item) => item.name"
      :filters="filters"
      :sorts="sorts"
      :search-text="search"
      :placeholder="label(admin ? 'adminSearch' : 'search')"
      :page-size="size"
      :error="denied ? t('forbidden') : error ? t(failure) : undefined"
      :pending="isFetching && !data"
      :partial="data?.partial ? t('diskPartial') : undefined"
    >
      <template #actions>
        <div class="disk-header">
          <h1>{{ t("disks") }}</h1>
          <template v-if="data && !error && !denied">
            <strong>{{
              !data.partial && !data.items.length
                ? t("diskEmpty")
                : label("total", { count: data.items.length })
            }}</strong>
            <span class="hot" v-if="data.items.some(hot)"
              >{{ label("hot") }} · {{ data.items.filter(hot).length }}</span
            >
          </template>
          <ElButton :loading="isFetching || pending" @click="refresh()">{{
            t("refresh")
          }}</ElButton>
        </div>
        <template v-if="data && !error && !denied">
          <p v-if="data.mode === 'mock'">{{ t("mock") }}</p>

          <p role="status" v-if="removed.length">
            {{ t("diskRemoved") }} · {{ removed.join(", ") }}
          </p>
          <p role="status" v-if="unverified.length">
            {{ t("diskUnverified") }} · {{ unverified.join(", ") }}
          </p>

          <p v-if="missing" role="alert">{{ label("locate") }}</p>
        </template>
      </template>
      <template #default="{ rows }">
        <table class="q-table disks">
          <thead>
            <tr>
              <th>{{ t("diskDevice") }}</th>
              <th>{{ label("model") }}</th>
              <th>{{ label("raw") }}</th>
              <th>{{ t("status") }}</th>
              <th>{{ label("temp") }}</th>
              <th>{{ label("power") }}</th>
              <th>SMART</th>
              <th>{{ label("sample") }}</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="item in rows"
              :key="key(item)"
              :class="{ selected: open && disk === item }"
              @click="show(item)"
            >
              <td>
                <button
                  type="button"
                  :data-search-target="item.name"
                  aria-haspopup="dialog"
                  :aria-expanded="open && disk === item"
                  @click.stop="show(item)"
                >
                  {{ item.name }}
                </button>
              </td>
              <td>{{ item.model || t("unknown") }}</td>
              <td>{{ capacity(item.capacity) }}</td>
              <td
                :class="{
                  bad: item.state === 'offline' || item.state === 'changed',
                }"
              >
                {{ state(item.state) }}
              </td>
              <td :class="{ hot: hot(item) }">
                {{
                  reading(item)?.celsius === undefined
                    ? t("unknown")
                    : reading(item)?.celsius + " °C"
                }}<small v-if="hot(item)">{{ label("high") }}</small>
              </td>
              <td>
                {{
                  t(
                    "power_" +
                      (sample(item)?.power?.mode ??
                        item.health?.power ??
                        "unknown"),
                  )
                }}
                <small v-if="sample(item)?.power"
                  >{{ label("before") }} ·
                  {{
                    new Date(sample(item)!.power!.at).toLocaleString(locale)
                  }}</small
                >
              </td>
              <td
                :class="{
                  bad: reading(item)?.state === 'bad',
                  good: reading(item)?.state === 'good',
                }"
              >
                {{ t("smart_" + smartState(item)) }}
                <small v-if="sample(item) && sample(item)?.code !== 'ok'">{{
                  t("check_" + sample(item)?.code)
                }}</small>
              </td>
              <td>
                {{
                  reading(item)
                    ? (sample(item)?.reading
                        ? label("current")
                        : label("past")) +
                      " · " +
                      new Date(reading(item)!.at).toLocaleString(locale)
                    : t("unknown")
                }}
              </td>
            </tr>
          </tbody>
        </table>
      </template>
    </ResourceList>
    <template v-if="tab === 'list' && data && !error && !denied">
      <p class="note">{{ label("hint") }} {{ label("role") }}</p>
      <ElDrawer
        v-model="open"
        size="min(640px, 60vw)"
        :title="t('disks') + ' · ' + (disk?.name ?? '')"
        :before-close="beforeClose"
        destroy-on-close
        @closed="closed"
      >
        <div v-if="disk" class="detail">
          <strong
            >{{ disk.model || t("unknown") }} · {{ capacity(disk.capacity) }} ·
            {{ state(disk.state) }}</strong
          >
          <p v-if="admin">
            {{ t("diskIdentity") }} ·
            <code>{{
              disk.fingerprint ||
              (disk.identity && disk.identity !== "known"
                ? state(disk.identity)
                : t("unknown"))
            }}</code>
          </p>
          <p v-if="sample(disk) && sample(disk)?.code !== 'ok'" role="status">
            {{ t("check_" + sample(disk)?.code) }}
          </p>
          <p v-if="disk.health || sample(disk)?.power">
            <Health
              :health="disk.health ?? { power: 'unknown', powerAt: 0 }"
              :sample="sample(disk)"
              :no-record="smartState(disk) === 'none'"
            />
          </p>
          <p v-else>SMART · {{ t("unknown") }} · {{ t("power_unknown") }}</p>
          <p class="note">{{ label("hint") }}</p>
          <h3>{{ label("relation") }}</h3>
          <p class="note">{{ t("diskHint") }} {{ label("role") }}</p>
          <table class="q-table" v-if="disk.nodes.length">
            <thead>
              <tr>
                <th>{{ t("diskDevice") }}</th>
                <th>{{ t("diskTargets") }}</th>
                <th>{{ t("diskMounts") }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="node in disk.nodes" :key="node.name">
                <td>{{ node.name }} · {{ t("disk_" + node.kind) }}</td>
                <td>
                  {{
                    node.targets.join(", ") ||
                    (data.partial ? t("unknown") : "—")
                  }}
                </td>
                <td>
                  {{
                    node.mounts?.join(", ") ||
                    t(node.mounts ? "diskNoDirectMount" : "unknown")
                  }}
                </td>
              </tr>
            </tbody>
          </table>

          <p v-else>{{ t("unknown") }}</p>
          <template
            v-if="
              canCheck &&
              disk.fingerprint &&
              smartTool !== 'missing' &&
              smartTool !== 'broken'
            "
          >
            <h3>{{ label("check") }}</h3>
            <Check
              @denied="denied = true"
              ref="check"
              :key="disk.name + disk.fingerprint"
              :name="disk.name"
              :fingerprint="disk.fingerprint"
            />
          </template>
          <template v-if="manageable">
            <h3>{{ label("init") }}</h3>
            <Initialize
              ref="init"
              v-if="canInit && disk.fingerprint"
              :key="disk.name + disk.fingerprint"
              :name="disk.name"
              :target="disk.fingerprint"
              @refresh="refetch()"
            />
            <p v-else>{{ label("blocked") }}</p>
          </template>
        </div>
      </ElDrawer>
      <Mounts v-if="manageable" :readonly="data.partial" />
    </template>
  </section>
</template>
<style scoped>
h1 {
  font-size: 23px;
  margin: 0;
}
.disks tbody td {
  padding-block: 8px;
}
.inventory > :deep(details) {
  border-top: 1px solid var(--el-border-color);
  padding-block: 12px;
}
.inventory > :deep(details > summary) {
  cursor: pointer;
  font-weight: 600;
}
.disk-header {
  display: flex;
  gap: 20px;
  align-items: center;
}
.disk-header .el-button {
  margin-left: auto;
}
.inventory,
.detail {
  overflow-wrap: anywhere;
}
.note {
  color: var(--el-text-color-regular);
  font-size: 13px;
}
.disks {
  table-layout: fixed;
}
.disks :is(td, th) {
  padding-inline: 10px;
}
.disks th:nth-child(6) {
  width: 18%;
}
.disks th:nth-child(8) {
  width: 15%;
}
.disks th:nth-child(2) {
  width: 14%;
}
.disks tr.selected {
  background: var(--q-soft);
}
.disks tbody tr {
  cursor: pointer;
}
.disks button {
  border: none;
  padding: 4px 0;
  font: inherit;
  font-weight: 600;
  color: var(--el-color-primary);
  background: none;
  cursor: pointer;
  overflow-wrap: anywhere;
  max-width: 100%;
}
.hot {
  color: var(--el-color-warning);
  font-weight: 600;
}
.disks small {
  display: block;
}
.bad {
  color: var(--el-color-danger);
}
.good {
  color: var(--el-color-success);
}
.detail h3 {
  border-top: 1px solid var(--el-border-color);
  padding-top: 14px;
  font-size: 16px;
}
.detail table {
  table-layout: fixed;
}
.detail :deep(.el-button) {
  height: auto;
  min-height: 36px;
  white-space: normal;
  line-height: 1.4;
  max-width: 100%;
}
</style>
