<script setup lang="ts">
import { computed, ref } from "vue";
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import type { paths } from "../../openapi";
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
  return (
    ["native", "mock"].includes(v.mode) &&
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
    v.points.every(
      (p) =>
        Number.isSafeInteger(p.at) &&
        validGroup(p.network) &&
        validGroup(p.disks) &&
        percentage(p.cpu) &&
        percentage(p.used) &&
        (p.load === undefined ||
          (Array.isArray(p.load) &&
            p.load.length === 3 &&
            p.load.every(metric))),
    )
  );
}
const denied = ref(false);
const { data, error, isPending } = useQuery({
  queryKey: ["monitor", client.getQueryData(["session"])],
  enabled: computed(() => !denied.value),
  gcTime: 0,
  retry: false,
  networkMode: "always",
  refetchInterval: 5000,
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
        denied.value = true;
        if (e.status === 401) client.setQueryData(["session"], null);
      }
      throw e;
    }
  },
});
const latest = computed(() => data.value?.points.at(-1));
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
function plot(
  points: Live["points"],
  samples: (number | undefined)[],
  max: number,
) {
  const end = latest.value?.at ?? 0;
  let path = "";
  points.forEach((p, i) => {
    const n = samples[i];
    if (n === undefined) return;
    // 缺测和断线区间不连线，单个样本保留可见圆点。
    const x = 300 - (end - p.at) / 3000;
    const y = 90 - (88 * n) / max;
    path +=
      (i && samples[i - 1] !== undefined && p.at - points[i - 1].at <= 10000
        ? "L"
        : "M") +
      x +
      " " +
      y +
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
const io = computed(() => {
  const points = data.value?.points ?? [];
  return (["network", "disks"] as const).map((key) => {
    const id = selected.value[key];
    const group = latest.value?.[key];
    const device = group?.devices.find((d) => d.id === id);
    const rates = points.map((p) =>
      id ? p[key].devices.find((d) => d.id === id)?.rates : p[key].total,
    );
    const labels = key === "network" ? ["ioRx", "ioTx"] : ["ioRead", "ioWrite"];
    const status =
      id && !device
        ? "ioOffline"
        : device?.failed
          ? "ioFailed"
          : !group?.devices.length
            ? group?.partial
              ? "ioFailed"
              : "empty"
            : !rates.at(-1)
              ? !id && group.partial
                ? "unknown"
                : "waitingSample"
              : "";
    return {
      key,
      title: key === "network" ? "netIO" : "diskIO",
      group,
      status,
      lines: labels.map((label, i) => {
        const samples = rates.map((r) => r?.[i]);
        const max = Math.max(1, ...samples.map((n) => n ?? 0));
        const current = samples.at(-1);
        return {
          label,
          path: plot(points, samples, max),
          max: bytes(max, true),
          current: current === undefined ? t("unknown") : bytes(current, true),
        };
      }),
    };
  });
});
const charts = computed(() => {
  const points = data.value?.points ?? [];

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
      current: value(samples.at(-1), unit),
    };
  });
});
</script>
<template>
  <Environment v-slot="{ snapshot, failed }">
    <p v-if="isPending" role="status">{{ t("fetching") }}</p>
    <p v-else-if="error" role="alert">
      {{
        t(
          error instanceof ApiError && error.status === 403
            ? "forbidden"
            : error instanceof ApiError && error.status === 401
              ? "unauthorized"
              : "monitorError",
        )
      }}
    </p>
    <p v-else-if="!latest">{{ t("empty") }}</p>
    <section v-else-if="data">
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
            snapshot.resources.some((r) => r.count === undefined) ||
            (data.points.length > 1 &&
              (latest.cpu === undefined ||
                data.cores.some((c) => c.usage === undefined)))
          "
        >
          · {{ t("incompleteData") }}</strong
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
      <p>
        {{ t("liveWindow") }} · {{ time(latest.at - 900000) }} –
        {{ time(latest.at) }}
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
            </svg>
          </div>
          <template v-if="chart.key === 'cpu'">
            <p v-if="latest.cpu === undefined && data.cores.length">
              {{ t("waitingSample") }}
            </p>
            <details v-if="data.cores.length">
              <summary>{{ t("cores") }} ({{ data.cores.length }})</summary>
              <div class="core-list">
                <span v-for="core in data.cores" :key="core.name"
                  >{{ core.name }} · {{ value(core.usage) }}</span
                >
              </div>
            </details>
          </template>
          <template v-else-if="chart.key === 'used' && mem">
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
                latest.load?.map((n) => value(n, "")).join(" / ") ??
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
                v-if="item.status === 'ioOffline'"
                :value="selected[item.key]"
              >
                {{ t("ioOffline") }}
              </option>
              <option
                v-for="d in item.group?.devices"
                :key="d.id"
                :value="d.id"
              >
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
              </svg>
            </div>
          </template>
        </article>
      </div>
    </section>
    <h3>{{ t("scanSummary") }}</h3>
  </Environment>
</template>
<style scoped>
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
select {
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
</style>
