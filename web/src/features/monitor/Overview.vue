<script setup lang="ts">
import Health from "../disks/Health.vue";
import { computed, ref, onUnmounted } from "vue";
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import type { paths } from "../../openapi";
import Sampling from "./Sampling.vue";
import Environment from "../environment/Environment.vue";
type Live =
  paths["/api/monitor"]["get"]["responses"][200]["content"]["application/json"]["data"];
const { t, locale } = useI18n();
const client = useQueryClient();
function metric(n: unknown): n is number {
  return typeof n === "number" && Number.isFinite(n) && n >= 0;
}
function percentage(n: unknown) {
  return n === undefined || (metric(n) && n <= 100);
}
type Group = Live["points"][number]["network"];
function validRates(r?: number[]) {
  return (
    r === undefined || (Array.isArray(r) && r.length === 2 && r.every(metric))
  );
}
function validGroup(g: Group) {
  return (
    typeof g.partial === "boolean" &&
    validRates(g.total) &&
    Array.isArray(g.devices) &&
    g.devices.every(
      (d) =>
        typeof d.id === "string" &&
        !!d.id &&
        typeof d.name === "string" &&
        typeof d.failed === "boolean" &&
        validRates(d.rates) &&
        (d.capacity === undefined || metric(d.capacity)),
    )
  );
}
function valid(v: Live) {
  const m = v.memory;
  const { activeSeconds: a, idleSeconds: i } = v.policy;
  return (
    ["native", "mock"].includes(v.mode) &&
    Number.isInteger(a) &&
    a >= 5 &&
    a <= 30 &&
    Number.isInteger(i) &&
    i >= 60 &&
    i <= 600 &&
    Array.isArray(v.sensors) &&
    v.sensors.every(
      (s) =>
        typeof s.name === "string" &&
        ["unknown", "failed", "sleeping", "ok"].includes(s.state) &&
        (s.state !== "ok" || Number.isFinite(s.celsius)) &&
        (!["ok", "sleeping"].includes(s.state) || Number.isSafeInteger(s.at)),
    ) &&
    [v.host, v.kernel].every((s) => s === undefined || typeof s === "string") &&
    (v.uptime === undefined || metric(v.uptime)) &&
    (m === undefined ||
      ([m.total, m.available, m.cached, m.swapTotal, m.swapUsed].every(
        metric,
      ) &&
        m.total > 0 &&
        m.available <= m.total &&
        m.swapUsed <= m.swapTotal)) &&
    Array.isArray(v.cores) &&
    v.cores.every((c) => typeof c.name === "string" && percentage(c.usage)) &&
    Array.isArray(v.points) &&
    v.points.every(validPoint)
  );
}
function validPoint(p: Live["points"][number]) {
  return (
    Number.isSafeInteger(p.at) &&
    validGroup(p.network) &&
    validGroup(p.disks) &&
    percentage(p.cpu) &&
    percentage(p.used) &&
    (p.load === undefined ||
      (Array.isArray(p.load) && p.load.length === 3 && p.load.every(metric)))
  );
}
const denied = ref(false);
const admin =
  client.getQueryData<{ role: string }>(["session"])?.role === "admin";
function deny(status: number) {
  denied.value = true;
  if (status === 401) client.setQueryData(["session"], null);
}
const { data, error, isPending, dataUpdatedAt } = useQuery<Live>({
  queryKey: ["monitor", client.getQueryData(["session"])],
  enabled: computed(() => !denied.value),
  gcTime: 0,
  retry: false,
  networkMode: "always",
  refetchInterval: (q) => (q.state.data?.policy.activeSeconds ?? 5) * 1000,
  queryFn: async ({ signal }) => {
    try {
      const v = await request<Live>("monitor", {
        signal: AbortSignal.any([signal, AbortSignal.timeout(8000)]),
      });
      if (!valid(v)) throw new Error();
      return v;
    } catch (e) {
      if (
        !signal.aborted &&
        e instanceof ApiError &&
        [401, 403].includes(e.status)
      ) {
        deny(e.status);
      }
      throw e;
    }
  },
});
const latest = computed(() => data.value?.points.at(-1));
const now = ref(Date.now());
const clock = setInterval(() => {
  now.value = Date.now();
}, 1000);
onUnmounted(() => clearInterval(clock));
const expired = computed(
  () =>
    data.value &&
    now.value - Math.min(dataUpdatedAt.value, latest.value?.at ?? Infinity) >
      data.value.policy.activeSeconds * 2000,
);
const mem = computed(() => data.value?.memory);
const uptime = computed(() => {
  const n = data.value?.uptime;
  return n === undefined
    ? t("unknown")
    : t("elapsed", {
        d: Math.floor(n / 86400),
        h: Math.floor(n / 3600) % 24,
        m: Math.floor(n / 60) % 60,
        s: n % 60,
      });
});
function size(n: number) {
  return (
    (n / 1024).toLocaleString(locale.value, { maximumFractionDigits: 2 }) +
    " MiB"
  );
}
function value(n?: number, unit = "%") {
  return n === undefined
    ? t("unknown")
    : n.toLocaleString(locale.value, { maximumFractionDigits: 2 }) + unit;
}
function time(at: number) {
  return new Date(at).toLocaleTimeString(locale.value, { hour12: false });
}
type History =
  paths["/api/monitor/history"]["get"]["responses"][200]["content"]["application/json"]["data"];
const ranges = [0, 15, 60, 1440, 10080, 43200, 525600, -1];
const range = ref(0),
  start = ref(""),
  finish = ref("");
const custom = computed(() => range.value === -1);
const end = computed(() =>
  custom.value ? Date.parse(finish.value) : (latest.value?.at ?? 0),
);
const begin = computed(() =>
  custom.value
    ? Date.parse(start.value)
    : end.value - (range.value || 15) * 60000,
);
const ready = computed(
  () =>
    begin.value >= 0 &&
    end.value > begin.value &&
    end.value - begin.value <= 31536000000,
);
const {
  data: history,
  error: historyError,
  isPending: loadingHistory,
} = useQuery({
  queryKey: ["history", range, start, finish, client.getQueryData(["session"])],
  enabled: computed(() => !!range.value && ready.value && !denied.value),
  retry: false,
  gcTime: 0,
  networkMode: "always",
  refetchInterval: 60000,
  queryFn: async ({ signal }) => {
    try {
      const from = begin.value,
        to = end.value;
      const rows = await request<History>(
        `monitor/history?from=${from}&to=${to}`,
        { signal: AbortSignal.any([signal, AbortSignal.timeout(10000)]) },
      );
      if (
        !Array.isArray(rows) ||
        !rows.every(
          (p, i) =>
            validPoint(p) &&
            p.at >= from &&
            p.at <= to &&
            (!i || p.at > rows[i - 1].at) &&
            [5000, 60000, 300000, 900000, 3600000].includes(p.step),
        )
      )
        throw new Error();
      return rows;
    } catch (e) {
      if (
        !signal.aborted &&
        e instanceof ApiError &&
        [401, 403].includes(e.status)
      )
        deny(e.status);
      throw e;
    }
  },
});
type Sample = Live["points"][number] & { step?: number };
const series = computed<Sample[]>(() =>
  range.value
    ? (history.value?.filter((p) => p.at >= begin.value) ?? [])
    : (data.value?.points ?? []),
);
const cursor = ref<number>();
const index = computed(() => {
  const i =
    cursor.value === undefined
      ? -1
      : series.value.findIndex((p) => p.at === cursor.value);
  return i < 0 ? series.value.length - 1 : i;
});
const focus = computed(() => series.value[index.value] ?? series.value.at(-1));
function x(at: number) {
  return (300 * (at - begin.value)) / (end.value - begin.value);
}
function hover(event: MouseEvent) {
  const box = (event.currentTarget as SVGElement).getBoundingClientRect();
  const at =
    begin.value +
    ((event.clientX - box.left) / box.width) * (end.value - begin.value);
  cursor.value = series.value.reduce((a, b) =>
    Math.abs(a.at - at) <= Math.abs(b.at - at) ? a : b,
  ).at;
}
function move(delta: number) {
  cursor.value =
    series.value[
      Math.min(series.value.length - 1, Math.max(0, index.value + delta))
    ]?.at;
}
function stamp(at: number) {
  return new Date(at).toLocaleString(locale.value, { hour12: false });
}
function plot(points: Sample[], samples: (number | undefined)[], max: number) {
  let path = "";
  points.forEach((p, i) => {
    const n = samples[i];
    if (n === undefined) return;
    // 缺测和断线区间不连线，单个样本保留可见圆点。
    const pos = x(p.at);
    const y = 90 - (88 * n) / max;
    path +=
      (i &&
      samples[i - 1] !== undefined &&
      p.at - points[i - 1].at <=
        (p.step ?? (data.value?.policy.activeSeconds ?? 5) * 1000) * 2
        ? "L"
        : "M") +
      pos.toFixed(3) +
      " " +
      y.toFixed(2) +
      "l0 0 ";
  });

  return path;
}
const selected = ref({ network: "", disks: "" });
function bytes(n: number, rate = false) {
  const i = Math.min(5, Math.floor(Math.log2(Math.max(1, n)) / 10));
  return value(
    n / 1024 ** i,
    " " + ["B", "KiB", "MiB", "GiB", "TiB", "PiB"][i] + (rate ? "/s" : ""),
  );
}
const ioPlots = computed(() => {
  const points = series.value;
  return (["network", "disks"] as const).map((key) => {
    const id = selected.value[key];
    const rates = points.map((p) =>
      id ? p[key].devices.find((d) => d.id === id)?.rates : p[key].total,
    );
    const labels = key === "network" ? ["ioRx", "ioTx"] : ["ioRead", "ioWrite"];
    return {
      key,
      title: key === "network" ? "netIO" : "diskIO",
      devices: Array.from(
        new Map(
          points.flatMap((p) => p[key].devices.map((d) => [d.id, d] as const)),
        ).values(),
      ),
      lines: labels.map((label, i) => {
        const samples = rates.map((r) => r?.[i]);
        const max = Math.max(1, ...samples.map((n) => n ?? 0));

        return {
          label,
          path: plot(points, samples, max),
          max: bytes(max, true),
          samples,
        };
      }),
    };
  });
});
// 移动游标只更新读数，长时间范围的路径保持缓存。
const io = computed(() =>
  ioPlots.value.map((item) => {
    const { key } = item;
    const id = selected.value[key];
    const group = focus.value?.[key];
    const device = group?.devices.find((d) => d.id === id);
    const status =
      id && !device
        ? "ioOffline"
        : device?.failed
          ? "ioFailed"
          : !group?.devices.length
            ? group?.partial
              ? "ioFailed"
              : "empty"
            : !(id ? device?.rates : group?.total)
              ? !id && group.partial
                ? "unknown"
                : "waitingSample"
              : "";

    return {
      ...item,
      group,
      status,
      lines: item.lines.map((line) => {
        const n = line.samples[index.value];
        return {
          ...line,
          current: n === undefined ? t("unknown") : bytes(n, true),
        };
      }),
    };
  }),
);
const plots = computed(() => {
  const points = series.value;

  return (["cpu", "used", "load"] as const).map((key) => {
    const samples = points.map((p) => (key === "load" ? p.load?.[0] : p[key]));
    const max =
      key === "load"
        ? Math.max(1, ...samples.map((n) => Math.ceil(n ?? 0)))
        : 100;
    const unit = key === "load" ? "" : "%";
    const path = plot(points, samples, max);
    return {
      key,
      title: key === "used" ? "memory" : key,
      path,
      max: max + unit,
      samples,
      unit,
    };
  });
});
const charts = computed(() =>
  plots.value.map((plot) => ({
    ...plot,
    current: value(plot.samples[index.value], plot.unit),
  })),
);
</script>
<template>
  <Environment v-slot="{ snapshot, failed }">
    <p v-if="isPending" role="status">{{ t("fetching") }}</p>
    <p v-else-if="error || denied" role="alert">
      {{
        t(
          denied && !(error instanceof ApiError && error.status === 401)
            ? "forbidden"
            : error instanceof ApiError && error.status === 401
              ? "unauthorized"
              : "monitorError",
        )
      }}
    </p>
    <p v-if="!isPending && !error && !denied && !latest">{{ t("empty") }}</p>
    <section v-if="data && latest && !denied">
      <p v-if="expired" role="alert">
        {{ t("staleSample") }} · {{ t("lastSample") }} {{ time(latest.at) }}
      </p>
      <div class="line">
        <strong
          >{{ t(data.mode) }} · {{ t("host") }}
          {{ data.host || t("unknown") }}</strong
        >
        <span>{{ t("kernel") }} {{ data.kernel || t("unknown") }}</span>
        <span>{{ t("uptime") }} {{ uptime }}</span>
        <span v-if="mem"
          >{{ t("ram") }} · {{ size(mem.total - mem.available) }} /
          {{ size(mem.total) }}</span
        >
      </div>
      <div v-if="latest.disks.devices.length" class="line">
        <strong>{{ t("ioCapacity") }}</strong>
        <span v-for="d in latest.disks.devices" :key="d.id"
          >{{ d.name }} ·
          {{
            d.capacity === undefined ? t("unknown") : bytes(d.capacity)
          }}</span
        >
      </div>
      <p class="health">
        {{ t("coverage") }}
        <strong
          v-if="
            failed ||
            expired ||
            error ||
            !data.sensors.length ||
            data.sensors.some((s) => s.state !== 'ok') ||
            !snapshot?.resources.length ||
            snapshot.stale ||
            !data.host ||
            !data.kernel ||
            data.uptime === undefined ||
            !mem ||
            !latest.load ||
            latest.network.partial ||
            latest.disks.partial ||
            !data.cores.length ||
            snapshot.resources.some(
              (r) => r.name !== 'rclone' && r.count === undefined,
            ) ||
            (data.points.length > 1 &&
              (latest.cpu === undefined ||
                data.cores.some((c) => c.usage === undefined)))
          "
        >
          · {{ t("incompleteData") }}</strong
        >
        <span v-if="!mem"> · {{ t("memory") }} {{ t("ioFailed") }}</span>
        <span v-if="!latest.load"> · {{ t("load") }} {{ t("ioFailed") }}</span>
        <span v-if="!data.cores.length"> · CPU {{ t("ioFailed") }}</span>
        <template v-for="item in io" :key="item.key">
          <span v-if="latest[item.key].partial">
            · {{ t(item.title) }} {{ t("incompleteData") }}</span
          >
          <span
            v-for="d in latest[item.key].devices.filter(
              (d) =>
                d.failed || (item.key === 'disks' && d.capacity === undefined),
            )"
            :key="d.id"
          >
            · {{ d.name }} {{ t("ioFailed") }}</span
          >
        </template>
        <span
          v-for="s in data.sensors.filter(
            (s) => s.alarm || s.state === 'failed',
          )"
          :key="s.name"
        >
          · {{ t("attention") }} {{ s.name }}
          {{ t(s.alarm ? "thermalAlarm" : "ioFailed") }}</span
        >
        <span v-if="snapshot?.helper === false"> · {{ t("helperDown") }}</span>
        <template v-for="r in snapshot?.resources" :key="r.name">
          <span v-if="['partial', 'missing', 'unavailable'].includes(r.state)">
            · {{ t("attention") }} {{ t(r.name) }} ({{
              t("scan_" + r.state)
            }})</span
          >
        </template>
      </p>
      <div class="line">
        <strong>{{ t("temperature") }}</strong>
        <span v-if="!data.sensors.length">{{ t("empty") }}</span>
        <span v-for="s in data.sensors" :key="s.name"
          >{{ s.name }} · <Health v-if="s.health" :health="s.health" /><template
            v-else
          >
            {{
              s.state === "ok"
                ? value(s.celsius, " °C")
                : t(s.state === "failed" ? "ioFailed" : s.state)
            }}
            <template v-if="s.at !== undefined">
              ·
              {{ t(s.state === "sleeping" ? "lastPowerSample" : "lastSample") }}
              {{ time(s.at) }}</template
            ></template
          ></span
        >
      </div>
      <div class="window">
        {{
          t("liveWindow", {
            active: data.policy.activeSeconds,
            idle: data.policy.idleSeconds,
          })
        }}

        <Sampling v-if="admin" :policy="data.policy" @denied="deny" />
      </div>
      <p v-if="data.historyFailed" role="alert">{{ t("historyFailed") }}</p>
      <p v-if="data.policy.historyDisabled">{{ t("historyDisabled") }}</p>
      <div class="line">
        <label
          >{{ t("timeRange") }}
          <select class="range" v-model="range" @change="cursor = undefined">
            <option v-for="r in ranges" :key="r" :value="r">
              {{ t("period" + r) }}
            </option>
          </select></label
        >
        <template v-if="custom">
          <label
            >{{ t("rangeStart") }} <input type="datetime-local" v-model="start"
          /></label>
          <label
            >{{ t("rangeEnd") }} <input type="datetime-local" v-model="finish"
          /></label>
        </template>
      </div>
      <p v-if="!ready && range" role="status">{{ t("invalidRange") }}</p>
      <p v-else-if="range && loadingHistory" role="status">
        {{ t("fetching") }}
      </p>
      <p v-else-if="range && historyError" role="alert">
        {{ t("historyError") }}
      </p>
      <p v-else-if="!series.length">{{ t("empty") }}</p>
      <template v-else>
        <p>
          {{ stamp(begin) }} – {{ stamp(end) }} · {{ t("sampleAt") }}
          {{ stamp(focus!.at) }}
        </p>
        <div class="charts">
          <article v-for="chart in charts" :key="chart.key">
            <div class="line">
              {{ t(chart.title) }} <b>{{ chart.current }}</b>
            </div>
            <div class="plot">
              <div>
                <small>{{ chart.max }}</small><small>0</small>
              </div>
              <svg
                viewBox="0 0 300 92"
                preserveAspectRatio="none"
                role="img"
                tabindex="0"
                @mousemove="hover"
                @mouseleave="cursor = undefined"
                @keydown.left.prevent="move(-1)"
                @keydown.right.prevent="move(1)"
                @blur="cursor = undefined"
                :aria-label="t(chart.title) + ' ' + chart.current"
              >
                <path
                  d="M0 2H300 M0 46H300 M0 90H300"
                  stroke="var(--el-border-color)"
                />
                <path
                  :d="chart.path"
                  fill="none"
                  stroke="var(--el-color-primary)"
                  stroke-width="2.5"
                  stroke-linecap="round"
                />
                <path
                  v-if="cursor !== undefined && focus"
                  :d="'M' + x(focus.at) + ' 0V92'"
                  stroke="currentColor"
                  stroke-dasharray="3 2"
                />
              </svg>
            </div>
            <template v-if="chart.key === 'cpu'">
              <p v-if="!range && latest.cpu === undefined && data.cores.length">
                {{ t("waitingSample") }}
              </p>
              <details v-if="!range && data.cores.length">
                <summary>{{ t("cores") }} ({{ data.cores.length }})</summary>
                <div class="core-list">
                  <span v-for="core in data.cores" :key="core.name"
                    >{{ core.name }} · {{ value(core.usage) }}</span
                  >
                </div>
              </details>
            </template>
            <template v-else-if="chart.key === 'used' && !range && mem">
              <div>
                {{ t("used") }} {{ size(mem.total - mem.available) }} ·
                {{ t("available") }} {{ size(mem.available) }}
              </div>
              <div>{{ t("cached") }} {{ size(mem.cached) }}</div>
              <div>
                {{ t("swap") }} {{ size(mem.swapUsed) }} /
                {{ size(mem.swapTotal) }}
              </div>
            </template>
            <template v-else-if="chart.key === 'load'"
              >{{ t("loadWindow") }}
              <div>
                {{
                  focus?.load?.map((n) => value(n, "")).join(" / ") ??
                  t("unknown")
                }}
              </div></template
            >
          </article>
        </div>
        <div class="charts io">
          <article v-for="item in io" :key="item.key">
            <label class="line"
              >{{ t(item.title) }}
              <select v-model="selected[item.key]" :aria-label="t(item.title)">
                <option value="">{{ t("ioTotal") }}</option>
                <option
                  v-if="
                    item.status === 'ioOffline' &&
                    !item.devices.some((d) => d.id === selected[item.key])
                  "
                  :value="selected[item.key]"
                >
                  {{ t("ioOffline") }}
                </option>
                <option v-for="d in item.devices" :key="d.id" :value="d.id">
                  {{ d.name }}
                </option>
              </select></label
            >
            <p v-if="item.group?.partial">{{ t("incompleteData") }}</p>
            <p v-if="item.status" role="status">{{ t(item.status) }}</p>
            <template v-for="line in item.lines" :key="line.label">
              <div class="line">
                {{ t(line.label) }} <b>{{ line.current }}</b>
              </div>
              <div class="plot">
                <div>
                  <small>{{ line.max }}</small><small>0</small>
                </div>
                <svg
                  viewBox="0 0 300 92"
                  preserveAspectRatio="none"
                  role="img"
                  tabindex="0"
                  @mousemove="hover"
                  @mouseleave="cursor = undefined"
                  @keydown.left.prevent="move(-1)"
                  @keydown.right.prevent="move(1)"
                  @blur="cursor = undefined"
                  :aria-label="t(line.label) + ' ' + line.current"
                >
                  <path
                    d="M0 2H300 M0 46H300 M0 90H300"
                    stroke="var(--el-border-color)"
                  />
                  <path
                    :d="line.path"
                    fill="none"
                    stroke="var(--el-color-primary)"
                    stroke-width="2.5"
                    stroke-linecap="round"
                  />
                  <path
                    v-if="cursor !== undefined && focus"
                    :d="'M' + x(focus.at) + ' 0V92'"
                    stroke="currentColor"
                    stroke-dasharray="3 2"
                  />
                </svg>
              </div>
            </template>
          </article>
        </div>
      </template>
    </section>
    <h3>{{ t("scanSummary") }}</h3>
  </Environment>
</template>
<style scoped>
.window {
  margin: 16px 0;
}
section {
  font-variant-numeric: tabular-nums;
}
.line,
.core-list {
  display: flex;
  gap: 8px 20px;
  flex-wrap: wrap;
  justify-content: space-between;
  overflow-wrap: anywhere;
}
.health {
  color: var(--el-text-color-regular);
}
.charts {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 16px;
  align-items: start;
}
.io {
  grid-template-columns: repeat(2, minmax(0, 1fr));
  margin-top: 16px;
}
input,
select {
  color-scheme: light dark;
  background: var(--el-bg-color);
  color: var(--el-text-color-primary);
  border: 1px solid var(--el-border-color);
  border-radius: 4px;
  padding: 6px;
}
small {
  white-space: nowrap;
}
article {
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;
  padding: 16px;
  line-height: 1.8;
}
b {
  font-size: 20px;
}
.plot {
  display: flex;
  gap: 8px;
  margin: 12px 0;
}
.plot div {
  width: 6.5em;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  color: var(--el-text-color-regular);
}
svg {
  min-width: 0;
  width: 100%;
  height: 100px;
}
summary {
  cursor: pointer;
}
.core-list {
  max-height: 220px;
  overflow: auto;
}
@container (max-width: 760px) {
  .charts {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
