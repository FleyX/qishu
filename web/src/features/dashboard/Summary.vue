<script setup lang="ts">
import { computed, onUnmounted, ref } from "vue";
import { ElButton } from "element-plus";
import { noticeText } from "../auth/noticeText";
import { useI18n } from "vue-i18n";
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { ApiError, request } from "../../api";
import type { paths } from "../../openapi";
import { write } from "../auth/session";
import { problem } from "../network/query";
import Health from "../disks/Health.vue";
import { useCapacity } from "../zfs/capacity";
import { Coin, Odometer, Lock, Operation } from "@element-plus/icons-vue";
import { messages } from "./messages";
import ProtectionSummary from "./ProtectionSummary.vue";

const links = {
  network: ["/network", "networkStatus"],
  disks: ["/disks", "disks"],
  pools: ["/zfs/pools", "pools"],
  arc: ["/zfs/pools", "pools"],
  protection: ["/protection", "protection"],
  failures: ["/tasks", "tasks"],
  operations: ["/operations", "operations"],
  services: ["/services", "services"],
  inbox: ["/notifications", "notifications"],
} as const;
const props = defineProps<{
  id: keyof typeof links | "pages";
  title: string;
  disconnected?: boolean;
}>();
const { t, locale } = useI18n();
const { t: label } = useI18n({ messages });
const capacity = useCapacity();
const client = useQueryClient();
const session = client.getQueryData<{ username: string; role: string }>([
  "session",
]);
const admin = session?.role === "admin";
const allowed = admin || !["operations", "arc"].includes(props.id);
const pages = Object.entries(links).filter(
  ([key]) => key !== "arc" && (admin || key !== "operations"),
);
const link = props.id === "pages" ? undefined : links[props.id];
const interval = props.id === "network" ? 5000 : 60000;
const now = ref(Date.now());
if (link && allowed) {
  const clock = setInterval(() => (now.value = Date.now()), 1000);
  onUnmounted(() => clearInterval(clock));
}

type Endpoint =
  | "network"
  | "disks"
  | "zfs/pools"
  | "zfs/monitor"
  | "protection"
  | "dashboard/stopped"
  | "tasks/failures"
  | "operations"
  | "notifications";
function get<P extends Endpoint>(path: P, signal: AbortSignal) {
  return request<
    paths[`/api/${P}`]["get"]["responses"][200]["content"]["application/json"]["data"]
  >(path, { signal });
}
async function load(signal: AbortSignal) {
  switch (props.id) {
    case "network": {
      const { interfaces } = await get("network", signal);
      if (!Array.isArray(interfaces)) throw new Error();
      return { network: interfaces };
    }
    case "disks": {
      const disks = await get("disks", signal);
      if (!Array.isArray(disks.items) || typeof disks.partial !== "boolean")
        throw new Error();
      return { disks };
    }
    case "pools": {
      const pools = await get("zfs/pools", signal);
      if (!Array.isArray(pools.items) || typeof pools.available !== "boolean")
        throw new Error();
      return { pools };
    }
    case "arc": {
      const { arc } = await get("zfs/monitor", signal);
      if (!arc?.state) throw new Error();
      return { arc };
    }
    case "protection": {
      const protection = await get("protection", signal);
      if (
        ![
          protection.rows,
          protection.cloud,
          protection.skipped,
          protection.failed,
        ].every(Array.isArray) ||
        !protection.rows.every(
          (r) => Array.isArray(r.checks) && Array.isArray(r.plans),
        )
      )
        throw new Error();
      return { protection };
    }
    case "failures": {
      const failures = await get("tasks/failures", signal);
      if (
        !Array.isArray(failures) ||
        failures.some(
          (r) => !r.timer || !Number.isSafeInteger(r.ended) || r.ended <= 0,
        )
      )
        throw new Error();
      return { failures };
    }
    case "operations":
      return { operations: (await get("operations", signal)).slice(0, 5) };
    case "inbox": {
      const inbox = await get("notifications", signal);
      if (!Number.isSafeInteger(inbox.unread) || inbox.unread < 0)
        throw new Error();
      return {
        inbox: {
          unread: inbox.unread,
          items: inbox.items.filter((r) => !r.read).slice(0, 5),
        },
      };
    }
    case "services": {
      const init = await write({ action: "list" }, signal);
      signal.throwIfAborted();
      const result = await request<
        paths["/api/services"]["post"]["responses"][200]["content"]["application/json"]["data"]
      >("services", { ...init, signal });
      if (!["ok", "partial"].includes(result.code)) throw new Error();
      let stopped: string[] | undefined;
      if (admin) {
        try {
          const names = await get("dashboard/stopped", signal);
          if (
            Array.isArray(names) &&
            names.every((name) => typeof name === "string" && name)
          )
            stopped = names;
        } catch (e) {
          signal.throwIfAborted();
          if (e instanceof ApiError && [401, 403].includes(e.status)) throw e;
        }
      }
      return {
        stopped,
        services: (result.units ?? []).filter((u) => u.active === "failed"),
        partial: result.code === "partial",
      };
    }
    default:
      throw new Error();
  }
}
const denied = ref(false);
const { data, error, isFetching, refetch, dataUpdatedAt } = useQuery({
  queryKey: [props.id, "widget", session],
  enabled: computed(() => allowed && !!link && !denied.value),
  retry: false,
  refetchOnReconnect: false,
  refetchOnWindowFocus: false,
  gcTime: 0,
  networkMode: "always",
  refetchInterval: ["failures", "disks", "pools", "arc", "protection"].includes(
    props.id,
  )
    ? false
    : interval,
  queryFn: async ({ signal }) => {
    try {
      return await load(AbortSignal.any([signal, AbortSignal.timeout(30000)]));
    } catch (e) {
      if (!signal.aborted && e instanceof ApiError) {
        if (e.status === 401) client.setQueryData(["session"], null);
        if (e.status === 403 || e.status === 401) denied.value = true;
      }
      throw e;
    }
  },
});
const empty = computed(() => {
  const r = data.value;
  if (!r) return false;
  if (r.services && (r.stopped?.length || (admin && !r.stopped))) return false;
  const rows = r.network ?? r.failures ?? r.operations ?? r.services;
  if (rows) return !rows.length && !r.partial;
  if (r.disks) return !r.disks.partial && !r.disks.items.length;
  return r.pools?.available && !r.pools.items.length;
});
</script>
<template>
  <p v-if="disconnected && (id === 'disks' || id === 'arc')" role="alert">
    {{ t(title) }} · {{ t("streamLost") }}
  </p>
  <section v-else>
    <h2 class="heading">
      <component
        v-if="['pools', 'disks', 'protection', 'operations'].includes(id)"
        :is="
          id === 'pools'
            ? Coin
            : id === 'disks'
              ? Odometer
              : id === 'protection'
                ? Lock
                : Operation
        "
      />
      <strong
        ><RouterLink
          v-if="link && allowed && !denied && title === link[1]"
          :to="link[0]"
          >{{ id === "disks" ? label("diskHealth") : t(title) }}</RouterLink
        ><template v-else>{{ t(title) }}</template></strong
      >
      <template v-if="link && allowed && !denied">
        <RouterLink v-if="title !== link[1]" :to="link[0]">{{
          t(link[1])
        }}</RouterLink>
        <ElButton size="small" :loading="isFetching" @click="refetch()">{{
          t("refresh")
        }}</ElButton>
      </template>
    </h2>
    <nav v-if="!link">
      <RouterLink v-for="[id, [path, label]] in pages" :key="id" :to="path">{{
        t(label)
      }}</RouterLink>
    </nav>
    <p v-else-if="!allowed" role="alert">{{ t("forbidden") }}</p>
    <p v-else-if="error" role="alert">
      {{
        t(
          error instanceof ApiError && error.status === 503
            ? "scan_unavailable"
            : problem(error, "sourceFailed"),
        )
      }}
    </p>
    <p v-else-if="!data" role="status">{{ t("fetching") }}</p>
    <template v-else>
      <small v-if="data.disks || data.pools || data.arc || data.protection">{{
        new Date(dataUpdatedAt).toLocaleString(locale)
      }}</small>
      <p v-if="now - dataUpdatedAt > interval * 2" role="alert">
        {{ t("widgetExpired") }}
      </p>
      <p v-if="empty">{{ t("empty") }}</p>
      <div class="records">
        <template v-if="data.network?.length">
          <small>{{ t("ioRx") }} / {{ t("ioTx") }}</small>
          <p v-for="n in data.network" :key="n.index">
            {{ n.name }} · {{ n.state || t("unknown") }} ·
            {{
              n.rates?.length === 2 && n.rates.every(Number.isFinite)
                ? n.rates.map((rate) => capacity(rate) + "/s").join(" / ")
                : t("unknown")
            }}
          </p>
        </template>
        <template v-if="data.disks">
          <p v-if="data.disks.partial" role="alert">{{ t("diskPartial") }}</p>
          <div class="thermal">
            <RouterLink
              v-for="disk in data.disks.items"
              :key="disk.name"
              :to="{ path: '/disks', query: { device: disk.name } }"
              :class="{
                heat:
                  (disk.health?.last?.celsius ?? -Infinity) >= 50 ||
                  disk.health?.last?.state === 'bad',
              }"
            >
              <small>{{ disk.name }}</small>
              <b>{{
                disk.health?.last?.celsius === undefined
                  ? t("unknown")
                  : disk.health.last.celsius + "°"
              }}</b>
            </RouterLink>
          </div>
          <small v-if="data.disks.items.length"
            >{{ t(data.disks.mode) }} · {{ label("diskNote") }} (°C)</small
          >
          <details v-if="data.disks.items.length">
            <summary>{{ label("detailReadings") }}</summary>
            <p v-for="disk in data.disks.items" :key="disk.name">
              {{ disk.name }} ·
              <Health v-if="disk.health" :health="disk.health" /><span v-else>{{
                t("unknown")
              }}</span>
            </p>
          </details>
        </template>
        <template v-if="data.pools">
          <p v-if="!data.pools.available">{{ t("scan_unavailable") }}</p>
          <template v-else>
            <div class="pool" v-for="pool in data.pools.items" :key="pool.name">
              <strong>{{ pool.name }}</strong>
              <span
                :class="pool.state.toUpperCase() === 'ONLINE' ? 'good' : 'heat'"
                >{{ pool.state }}</span
              >
              <div>
                <b>{{ capacity(pool.allocated) }}</b> /
                {{ capacity(pool.capacity) }}
              </div>
              <template
                v-if="
                  pool.capacity &&
                  pool.allocated !== undefined &&
                  pool.allocated <= pool.capacity
                "
              >
                <progress
                  :value="pool.allocated"
                  :max="pool.capacity"
                  :aria-label="t('widgetSpace')"
                ></progress>
                <div>
                  {{ Math.round((pool.allocated / pool.capacity) * 100) }}% ·
                  {{ label("freePool") }}
                  {{ capacity(pool.capacity - pool.allocated) }}
                </div>
              </template>
              <small>{{ t(data.pools.mode) }} · {{ t("widgetSpace") }}</small>
            </div>
          </template>
        </template>
        <template v-if="data.arc">
          <p v-if="data.arc.state !== 'ok'" role="alert">
            {{
              t(
                data.arc.state === "partial"
                  ? "poPartial"
                  : data.arc.state === "unavailable"
                    ? "scan_unavailable"
                    : "sourceFailed",
              )
            }}
          </p>
          <p v-if="['ok', 'partial'].includes(data.arc.state)">
            {{ t("arcSize") }} · {{ capacity(data.arc.size) }} /
            {{ capacity(data.arc.target) }}
          </p>
        </template>
        <ProtectionSummary v-if="data.protection" :overview="data.protection" />
        <p v-for="(run, i) in data.failures" :key="i">
          <RouterLink :to="{ path: '/tasks', query: { timer: run.timer } }">{{
            run.timer
          }}</RouterLink>
          · {{ new Date(run.ended).toLocaleString(locale) }}
        </p>
        <small v-if="data.operations?.length">{{
          t("widgetOperations")
        }}</small>
        <p v-for="op in data.operations" :key="op.id">
          {{ op.id }} · {{ t(op.status) }} · {{ t(op.result) }}
        </p>
        <p v-if="data.partial" role="alert">{{ t("poPartial") }}</p>
        <small v-if="data.services && !admin">{{
          t("widgetFailedOnly")
        }}</small>
        <p v-if="data.services && admin && !data.stopped" role="alert">
          {{ t("widgetStopsUnavailable") }}
        </p>
        <p v-for="name in data.stopped" :key="name">
          {{ name }} · {{ t("widgetStopped") }}
        </p>
        <p v-for="unit in data.services" :key="unit.name">
          {{ unit.name }} · {{ unit.sub }}
        </p>
        <template v-if="data.inbox"
          ><strong>{{ t("unreadCount", { count: data.inbox.unread }) }}</strong>
          <p v-for="item in data.inbox.items" :key="item.id">
            {{ noticeText(item.content, t) }}
          </p></template
        >
      </div>
    </template>
  </section>
</template>
<style scoped>
.heading,
nav {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}
.heading strong {
  margin-right: auto;
}
.records {
  max-height: 22rem;
  overflow: auto;
  overflow-wrap: anywhere;
}
a {
  color: var(--el-text-color-primary);
  text-decoration: none;
}
p {
  margin: 8px 0;
}

a:hover {
  text-decoration: underline;
}
section:not(.q-panel) .heading {
  margin-top: 0;
}
.heading {
  font-size: 14px;
  min-height: 36px;
  gap: 6px;
}
.heading svg {
  width: 18px;
  height: 18px;
  color: var(--el-color-primary);
}
.thermal {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-bottom: 10px;
}
.thermal a {
  flex: 1 1 36px;
  text-align: center;
  padding-block: 6px;
  border-block: 1px solid var(--el-border-color);
}
.thermal b {
  display: block;
  font-size: 16px;
}
.heat {
  color: var(--el-color-warning);
  background: var(--q-attention);
}
.good {
  color: var(--el-color-success);
}
.pool > span {
  float: right;
}
.pool b {
  font-size: 24px;
}
.pool div {
  margin-block: 8px;
}
.pool + .pool {
  border-top: 1px solid var(--el-border-color);
  padding-top: 10px;
  margin-top: 10px;
}
progress {
  width: 100%;
  height: 12px;
  accent-color: var(--el-color-primary);
}
summary {
  cursor: pointer;
  margin-top: 8px;
}
small,
summary {
  color: var(--el-text-color-regular);
}
</style>
