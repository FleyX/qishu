<script setup lang="ts">
import Trend from "./Trend.vue";
import { messages } from "../dashboard/messages";
import {
  Cpu,
  DataLine,
  Connection,
  Monitor,
  Platform,
  Histogram,
} from "@element-plus/icons-vue";
import Health from "../disks/Health.vue";
import { computed, ref, onUnmounted } from "vue";
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import type { paths } from "../../openapi";
import Sampling from "./Sampling.vue";
import Environment from "../environment/Environment.vue";
defineProps<{ integrated?: boolean }>();
const { t: label } = useI18n({ messages });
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
const session = client.getQueryData<{ role: string; observation?: boolean }>([
  "session",
]);
const admin = session?.role === "admin" && !session.observation;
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
      p.at - points[i - 1].at <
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
    const max = rates.reduce(
      (peak, pair) => Math.max(peak, pair?.[0] ?? 0, pair?.[1] ?? 0),
      1,
    );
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

const available = computed(
  () => !!(data.value && latest.value && !denied.value),
);
const chartReady = computed(
  () =>
    available.value &&
    ready.value &&
    (!range.value || (!loadingHistory.value && !historyError.value)) &&
    series.value.length > 0,
);
function axis(at: number) {
  return range.value > 1440 || custom.value
    ? new Date(at).toLocaleDateString(locale.value)
    : time(at).slice(0, 5);
}
const scale = computed(() => ({
  begin: axis(begin.value),
  end: axis(end.value),
  cursor:
    cursor.value !== undefined && focus.value ? x(focus.value.at) : undefined,
}));
function description(title: string, reading: string) {
  return [
    t(title),
    reading,
    focus.value && stamp(focus.value.at),
    label("keyboard"),
  ].join(" · ");
}
</script>
<template>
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

    <div class="strip line q-panel">
      <Platform /><strong>{{ data.host || t("unknown") }}</strong>
      <span>{{ t(data.mode) }}</span><span>{{ t("uptime") }} {{ uptime }}</span>
      <span v-if="mem">{{ t("ram") }} · {{ bytes(mem.total * 1024) }}</span>
      <details>
        <summary>{{ label("details") }}</summary>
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
        <div class="line">
          <strong>{{ t("temperature") }}</strong>
          <span v-if="!data.sensors.length">{{ t("empty") }}</span>
          <span v-for="s in data.sensors" :key="s.name"
            >{{ s.name }} ·
            <Health v-if="s.health" :health="s.health" /><template v-else>
              {{
                s.state === "ok"
                  ? value(s.celsius, " °C")
                  : t(s.state === "failed" ? "ioFailed" : s.state)
              }}
              <template v-if="s.at !== undefined">
                ·
                {{
                  t(s.state === "sleeping" ? "lastPowerSample" : "lastSample")
                }}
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
      </details>
    </div>
  </section>
  <slot
    name="alerts"
    :sensors="available ? data?.sensors : undefined"
    :live="available || isPending"
  />
  <template v-if="data && available">
    <p v-if="data.historyFailed" role="alert">{{ t("historyFailed") }}</p>
    <p v-if="data.policy.historyDisabled">{{ t("historyDisabled") }}</p>
    <div class="line period">
      <strong>{{ label("trends") }}</strong>
      <label
        >{{ t("timeRange") }}
        <select class="range" v-model="range" @change="cursor = undefined">
          <option v-for="r in ranges" :key="r" :value="r">
            {{ t("period" + r) }}
          </option>
        </select></label
      >
      <small v-if="ready">{{ stamp(begin) }} – {{ stamp(end) }}</small>
      <small v-if="chartReady && focus"
        >{{ t("sampleAt") }} {{ stamp(focus.at) }}</small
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
  </template>
  <div
    class="q-grid"
    :class="chartReady ? ['charts', { integrated }] : 'fallback'"
    v-if="integrated || chartReady"
  >
    <slot name="capacity" />
    <template v-if="chartReady && data && latest">
      <article
        class="q-panel"
        v-for="chart in charts.slice(0, 2)"
        :key="chart.key"
      >
        <h2>
          <component :is="chart.key === 'cpu' ? Cpu : Histogram" />{{
            t(chart.title)
          }}
          <small v-if="!range && chart.key === 'used' && mem"
            >{{ bytes((mem.total - mem.available) * 1024) }} /
            {{ bytes(mem.total * 1024) }}</small
          >
          <small v-if="!range && chart.key === 'cpu' && data.cores.length"
            >{{ t("cores") }} · {{ data.cores.length }}</small
          >
        </h2>
        <b>{{ chart.current }}</b>
        <Trend
          v-bind="scale"
          :lines="[chart]"
          :max="chart.max"
          :label="description(chart.title, chart.current)"
          @hover="hover"
          @move="move"
          @reset="cursor = undefined"
        />
        <p
          v-if="
            chart.key === 'cpu' &&
            !range &&
            latest.cpu === undefined &&
            data.cores.length
          "
        >
          {{ t("waitingSample") }}
        </p>
      </article>
      <div class="io">
        <article class="q-panel" v-for="item in io" :key="item.key">
          <h2>
            <component :is="item.key === 'network' ? Connection : Monitor" />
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
          </h2>
          <div class="readings">
            <div v-for="line in item.lines" :key="line.label">
              <small>{{ t(line.label) }}</small> <b>{{ line.current }}</b>
            </div>
          </div>
          <Trend
            v-bind="scale"
            :lines="item.lines"
            :max="item.lines[0].max"
            :label="
              description(
                item.title,
                item.lines.map((l) => t(l.label) + ' ' + l.current).join(' / '),
              )
            "
            @hover="hover"
            @move="move"
            @reset="cursor = undefined"
          />
          <p v-if="item.group?.partial">{{ t("incompleteData") }}</p>
          <p v-if="item.status" role="status">{{ t(item.status) }}</p>
        </article>
      </div>
    </template>
    <slot name="storage" />
  </div>
  <section v-if="data && latest && !denied">
    <details class="extra">
      <summary>
        {{ label("loadDetail") }} · {{ t("loadWindow") }}
        {{
          chartReady
            ? (focus?.load?.map((n) => value(n, "")).join(" / ") ??
              t("unknown"))
            : t("unknown")
        }}
      </summary>
      <article v-if="chartReady" class="q-panel">
        <h2><DataLine />{{ t("load") }} · {{ charts[2].current }}</h2>
        <Trend
          v-bind="scale"
          :lines="[charts[2]]"
          :max="charts[2].max"
          :label="description('load', charts[2].current)"
          @hover="hover"
          @move="move"
          @reset="cursor = undefined"
        />
        <details v-if="!range && data.cores.length">
          <summary>{{ t("cores") }} ({{ data.cores.length }})</summary>
          <div class="line">
            <span v-for="core in data.cores" :key="core.name"
              >{{ core.name }} · {{ value(core.usage) }}</span
            >
          </div>
        </details>
        <div v-if="!range && mem">
          {{ t("available") }} {{ size(mem.available) }} · {{ t("cached") }}
          {{ size(mem.cached) }} · {{ t("swap") }} {{ size(mem.swapUsed) }} /
          {{ size(mem.swapTotal) }}
        </div>
      </article>
      <Environment v-slot="{ snapshot, failed }">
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
          <span v-if="!latest.load">
            · {{ t("load") }} {{ t("ioFailed") }}</span
          >
          <span v-if="!data.cores.length"> · CPU {{ t("ioFailed") }}</span>
          <template v-for="item in io" :key="item.key">
            <span v-if="latest[item.key].partial">
              · {{ t(item.title) }} {{ t("incompleteData") }}</span
            >
            <span
              v-for="d in latest[item.key].devices.filter(
                (d) =>
                  d.failed ||
                  (item.key === 'disks' && d.capacity === undefined),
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
          <span v-if="snapshot?.helper === false">
            · {{ t("helperDown") }}</span
          >
          <template v-for="r in snapshot?.resources" :key="r.name">
            <span
              v-if="['partial', 'missing', 'unavailable'].includes(r.state)"
            >
              · {{ t("attention") }} {{ t(r.name) }} ({{
                t("scan_" + r.state)
              }})</span
            >
          </template>
        </p>

        <h3>{{ t("scanSummary") }}</h3>
      </Environment>
    </details>
  </section>
</template>
<style scoped>
.strip,
.line,
.readings,
h2 {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 14px;
  overflow-wrap: anywhere;
}
.strip {
  padding-block: 12px;
}
.strip details {
  margin-inline-start: auto;
}
.strip details[open] {
  width: 100%;
}
.strip .line,
.window {
  margin-top: 12px;
}
.strip > svg,
h2 svg {
  width: 18px;
  height: 18px;
  color: var(--el-color-primary);
  flex-shrink: 0;
}
.period {
  margin-block: 12px;
}
.period small:last-child,
h2 small {
  margin-left: auto;
}
small,
summary {
  color: var(--el-text-color-regular);
  font-size: 12px;
  font-weight: 400;
}
summary {
  cursor: pointer;
  font-size: 13px;
}
.charts {
  --q-columns: 3;
}
.charts.integrated {
  --q-columns: 12;
}
.io {
  display: contents;
}
.io article:last-child {
  grid-column: 1/-1;
}
.integrated > :deep(.q-panel),
.integrated > article,
.integrated .io article {
  grid-column: span 3;
}
.integrated .io article:last-child,
.integrated > :deep([data-widget="disks"]),
.integrated > :deep([data-widget="protection"]) {
  grid-column: span 4;
}
.fallback {
  --q-columns: 3;
}
h2 {
  min-height: 36px;
  gap: 5px;
}
label.line {
  flex: 1;
  gap: 4px;
}
select,
input {
  max-width: 100%;
  color: var(--el-text-color-primary);
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color);
  border-radius: 4px;
  padding: 5px;
}
h2 select {
  margin-left: auto;
  max-width: 100%;
  padding: 3px;
  font-size: 12px;
}
b {
  font-size: 29px;
  line-height: 1.3;
}
.readings {
  min-height: 38px;
  gap: 4px 14px;
}
.readings b {
  font-size: 16px;
  white-space: nowrap;
}
.readings small {
  border-bottom: 2px solid var(--el-color-primary);
}
.readings div + div small {
  border-bottom: 2px dashed var(--q-second);
}
.extra {
  margin-top: 12px;
}
.extra > summary {
  margin-bottom: 8px;
}
p {
  margin: 6px 0;
}
@container (max-width:760px) {
  .charts {
    --q-columns: 1;
  }
}
</style>
