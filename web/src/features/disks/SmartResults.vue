<script setup lang="ts">
import { computed, watch } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { ApiError, request } from "../../api";
import type { paths } from "../../openapi";
type History =
  paths["/api/disks/history"]["get"]["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ timer?: string }>();
const emit = defineEmits<{ denied: [] }>();
const { t, locale } = useI18n({
  messages: {
    "zh-CN": {
      empty: "暂无自检记录",
      partial: "记录不完整",
      hint: "仅刷新保存的记录。请在磁盘列表主动检测以核对最新报告。",
      manual: "手动",
      short: "短测",
      long: "长测",
      started: "已启动",
      inProgress: "进行中",
      passed: "通过",
      failed: "自检失败",
      startFailed: "启动失败",
      unknown: "结果未知",
      busy: "跳过 · 设备忙",
      running: "跳过 · 已在自检",
      sleeping: "跳过 · 休眠",
      powerUnknown: "跳过 · 电源状态未核实",
      unsupported: "跳过 · 不支持",
      unverified: "未能核实",
      identity: "无法定位原盘",
      changed: "设备已变化",
      tool: "工具不可用",
      last: "同名计划最近一轮",
      source: "来源与轮次",
      disk: "磁盘与稳定标识",
      result: "逐盘结果",
      time: "开始时间",
    },
    en: {
      empty: "No self-test records",
      partial: "Incomplete history",
      hint: "Refresh reads saved records only. Run a health check from the disk list to reconcile the latest report.",
      manual: "Manual",
      short: "Short",
      long: "Long",
      started: "Started",
      inProgress: "In progress",
      passed: "Passed",
      failed: "Self-test failed",
      startFailed: "Start failed",
      unknown: "Result unknown",
      busy: "Skipped · busy",
      running: "Skipped · already testing",
      sleeping: "Skipped · sleeping",
      powerUnknown: "Skipped · power unverified",
      unsupported: "Skipped · unsupported",
      unverified: "Unverified",
      identity: "Original disk not found",
      changed: "Device changed",
      tool: "Tool unavailable",
      last: "Latest run under this name",
      source: "Source and run",
      disk: "Disk and stable ID",
      result: "Per-disk result",
      time: "Start time",
    },
  },
});
const { data, error, isFetching, refetch } = useQuery<History>({
  queryKey: ["smartHistory"],
  retry: false,
  gcTime: 0,
  refetchInterval: (q) => (q.state.error ? false : 15000),
  queryFn: async ({ signal }) => {
    const h = await request<History>("disks/history", { signal });
    if (!Array.isArray(h.items) || typeof h.partial !== "boolean")
      throw new Error();
    return h;
  },
});
watch(error, (e) => {
  if (e instanceof ApiError && [401, 403].includes(e.status)) emit("denied");
});
const latest = computed(() => {
  const rows = data.value?.items.filter((r) => r.timer === props.timer) ?? [];
  const group = rows.filter((r) => r.run === rows[0]?.run);
  const counts = new Map<string, number>();
  for (const r of group) counts.set(r.state, (counts.get(r.state) ?? 0) + 1);
  return { first: group[0], partial: group.length !== group[0]?.size, counts };
});
</script>
<template>
  <div :aria-busy="isFetching">
    <template v-if="!timer"
      ><ElButton :disabled="isFetching" @click="refetch()">{{
        t("refresh")
      }}</ElButton>
      <p>{{ t("hint") }}</p></template
    >
    <p v-if="error" role="alert">{{ t("ioFailed") }}</p>
    <p v-else-if="!data">{{ t("fetching") }}</p>
    <template v-else>
      <span
        v-if="data.partial || (timer && latest.first && latest.partial)"
        role="alert"
        >{{ t("partial") }}</span
      >
      <div v-if="timer && latest.first">
        {{ t("last") }} · {{ new Date(latest.first.at).toLocaleString(locale) }}
        <span v-for="[state, count] in latest.counts" :key="state">
          · {{ t(state) }} × {{ count }}</span
        >
      </div>
      <template v-if="!timer">
        <p v-if="!data.items.length && !data.partial">{{ t("empty") }}</p>
        <div v-if="data.items.length" class="records">
          <table class="q-table">
            <thead>
              <tr>
                <th v-for="k in ['time', 'source', 'disk', 'result']" :key="k">
                  {{ t(k) }}
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="r in data.items" :key="r.timer + r.run + r.target">
                <td>{{ new Date(r.at).toLocaleString(locale) }}</td>
                <td>
                  {{ r.timer === "manual" ? t("manual") : r.timer
                  }}<br /><code>{{ r.run }}</code>
                </td>
                <td>
                  {{ r.device || "—" }}<br /><code>{{ r.target }}</code>
                </td>
                <td>{{ t(r.test) }} · {{ t(r.state) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>
    </template>
  </div>
</template>
<style scoped>
.records {
  overflow: auto;
}
code {
  overflow-wrap: anywhere;
}
td {
  white-space: normal;
  max-width: 24rem;
}
</style>
