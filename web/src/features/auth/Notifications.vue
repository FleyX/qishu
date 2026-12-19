<script setup lang="ts">
import EditSurface from "../../components/EditSurface.vue";
import { ref, computed, watch } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { ElButton } from "element-plus";
import { noticeText } from "./noticeText";
import { useI18n } from "vue-i18n";
import { channelKinds } from "./channelKinds";
import Channels from "./Channels.vue";
import Alerts from "./Alerts.vue";
import ResourceList, {
  type ListCriteria,
} from "../../components/ResourceList.vue";
import { notificationMessages } from "./notificationMessages";
import { request } from "../../api";
import { message, write } from "./session";
import type { paths } from "../../openapi";
type API = paths["/api/notifications"];
type Inbox =
  API["get"]["responses"][200]["content"]["application/json"]["data"];
type Deliveries =
  paths["/api/deliveries"]["get"]["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ admin: boolean }>();
const policyOpen = ref(false),
  policy = ref<InstanceType<typeof Alerts>>(),
  denial = ref("");
watch(
  () => props.admin,
  () => {
    policyOpen.value = false;
    denial.value = "";
  },
);
const { t, locale } = useI18n();
const { t: local } = useI18n({ messages: notificationMessages });
const before = ref(0),
  deliveryBefore = ref(0),
  busy = ref(false),
  failure = ref("");
function cursor(id: number) {
  return id ? "?before=" + id : "";
}
const options = { retry: false, gcTime: 0, refetchOnReconnect: false } as const;
const { data, error, isPending, refetch, isFetching } = useQuery({
  ...options,
  queryKey: ["notifications", before],
  queryFn: async ({ signal }) => {
    const result = await request<Inbox>(
      "notifications" + cursor(before.value),
      { signal },
    );
    if (
      !Number.isSafeInteger(result?.unread) ||
      result.unread < 0 ||
      !Array.isArray(result.items) ||
      result.items.some(
        (r) =>
          !Number.isSafeInteger(r.id) ||
          !Number.isFinite(r.createdAt) ||
          typeof r.content !== "string" ||
          typeof r.read !== "boolean",
      )
    )
      throw new Error();
    return result;
  },
});
const {
  data: records,
  error: recordError,
  isPending: pending,
  refetch: reload,
  isFetching: refreshing,
} = useQuery({
  ...options,
  enabled: computed(() => props.admin),
  queryKey: ["deliveries", deliveryBefore],
  queryFn: async ({ signal }) => {
    const rows = await request<Deliveries>(
      "deliveries" + cursor(deliveryBefore.value),
      { signal },
    );
    if (
      !Array.isArray(rows) ||
      rows.some(
        (r) =>
          !Number.isSafeInteger(r.id) ||
          !Number.isFinite(r.createdAt) ||
          !channelKinds.includes(r.channel) ||
          !["success", "failed", "suppressed", "pending", "unknown"].includes(
            r.result,
          ) ||
          !["", "timeout", "rejected", "unavailable"].includes(r.reason),
      )
    )
      throw new Error();
    return rows;
  },
});
// 只识别告警模块写入的固定格式，保留原文，不推断资源当前状态。
const inbox = computed(() =>
  (data.value?.items ?? []).map((row) => {
    const level = /^\[(info|warning|critical)\] /.exec(row.content)?.[1];
    const category = !level
      ? "general"
      : row.content.endsWith("恢复 / recovered")
        ? "recovered"
        : "alert";
    return { ...row, level, category, text: noticeText(row.content, t) };
  }),
);
type Item = (typeof inbox.value)[number];
const inboxFilters = computed(() => [
  {
    key: "read",
    label: t("status"),
    options: [
      { value: "read", label: t("seen") },
      { value: "unread", label: local("unread") },
    ],
    matches: (row: Item, value: string) => row.read === (value === "read"),
  },
  {
    key: "category",
    label: local("category"),
    options: ["alert", "recovered", "general"].map((value) => ({
      value,
      label: local(value),
    })),
    matches: (row: Item, value: string) => row.category === value,
  },
  {
    key: "level",
    label: t("alertLevel"),
    options: ["info", "warning", "critical"].map((value) => ({
      value,
      label: t("level_" + value),
    })),
    matches: (row: Item, value: string) => row.level === value,
  },
]);
const deliveryFilters = computed(() => [
  {
    key: "channel",
    label: t("channel"),
    options: channelKinds.map((value) => ({ value, label: t(value) })),
    matches: (row: Deliveries[number], value: string) => row.channel === value,
  },
  {
    key: "result",
    label: t("result"),
    options: ["success", "failed", "suppressed", "pending", "unknown"].map(
      (value) => ({ value, label: t(value) }),
    ),
    matches: (row: Deliveries[number], value: string) => row.result === value,
  },
]);
watch([error, recordError], (errors) => {
  const reason = errors
    .map(message)
    .find((code) => ["unauthorized", "forbidden"].includes(code));
  if (reason) {
    denial.value = reason;
    policyOpen.value = false;
  }
});
const criteria = ref<ListCriteria>({});
const heading = ref<HTMLElement>();
async function mark(id: number, event: MouseEvent) {
  // 仅看未读时已读行会消失，提前移到稳定标题，避免刷新后丢失焦点。
  const button = event.currentTarget;
  if (button instanceof HTMLElement && button === document.activeElement) {
    if (criteria.value.filters?.read === "unread") heading.value?.focus();
    else button.closest("td")?.focus();
  }
  busy.value = true;
  failure.value = "";
  try {
    const body: API["post"]["requestBody"]["content"]["application/json"] = {
      id,
    };
    const result = await request<
      API["post"]["responses"][200]["content"]["application/json"]["data"]
    >("notifications", await write(body));
    if (result?.status !== "ok") throw new Error();
  } catch (e) {
    failure.value = message(e);
  } finally {
    await refetch();
    busy.value = false;
  }
}
</script>
<template>
  <section class="q-panel">
    <h2 ref="heading" tabindex="-1">
      {{ t("inbox") }}
      <small v-if="data && !error" role="status">{{
        t("unreadCount", { count: data.unread })
      }}</small>
    </h2>
    <p>{{ local("meaning") }}</p>
    <p v-if="failure" role="alert">{{ t(failure) }}</p>
    <ResourceList
      v-model:criteria="criteria"
      :rows="inbox"
      :search-text="(row) => row.text"
      :filters="inboxFilters"
      :page-size="50"
      :placeholder="local('batch')"
      :pending="isPending"
      :error="error ? t(message(error)) : undefined"
    >
      <template #actions
        ><div class="toolbar">
          <ElButton
            v-if="admin && !denial"
            class="edit-policy"
            @click="policyOpen = true"
            >{{ t("alerts") }}</ElButton
          >
          <ElButton v-if="before" :disabled="busy" @click="before = 0">{{
            t("latest")
          }}</ElButton>
          <ElButton
            v-if="!error && data?.items.length === 50"
            :disabled="busy"
            @click="before = data.items[49].id"
            >{{ t("older") }}</ElButton
          >
          <ElButton
            :disabled="busy || isFetching"
            @click="
              failure = '';
              refetch();
            "
            >{{ t("refresh") }}</ElButton
          >
        </div> </template
      ><template #default="{ rows }"
        ><table class="q-table">
          <thead>
            <tr>
              <th>{{ t("time") }}</th>
              <th>{{ t("inbox") }}</th>
              <th>{{ local("category") }}</th>
              <th>{{ t("alertLevel") }}</th>
              <th>{{ t("status") }}</th>
              <th>{{ t("operation") }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in rows" :key="row.id">
              <td>{{ new Date(row.createdAt).toLocaleString(locale) }}</td>
              <td>
                <strong v-if="!row.read">{{ row.text }}</strong><template
                  v-else
                  >{{ row.text }}</template
                >
              </td>
              <td :class="row.category">{{ local(row.category) }}</td>
              <td :class="row.level">
                {{ row.level ? t("level_" + row.level) : "—" }}
              </td>
              <td>{{ row.read ? t("seen") : local("unread") }}</td>
              <td tabindex="-1">
                <span v-if="row.read">—</span
                ><ElButton
                  v-else
                  :disabled="busy"
                  @click="mark(row.id, $event)"
                  >{{ t("markRead") }}</ElButton
                >
              </td>
            </tr>
          </tbody>
        </table></template
      ></ResourceList
    >
  </section>
  <template v-if="admin">
    <p v-if="denial" role="alert">{{ t(denial) }}</p>
    <EditSurface
      drawer
      v-if="policyOpen"
      :title="t('alerts')"
      :busy="policy?.busy"
      @cancel="policyOpen = false"
      ><Alerts
        ref="policy"
        @denied="
          denial = $event;
          policyOpen = false;
        "
      /><ElButton :disabled="policy?.busy" @click="policyOpen = false">{{
        t("dsClose")
      }}</ElButton></EditSurface
    >
    <section class="q-panel">
      <Channels
        @tested="
          deliveryBefore = 0;
          reload();
        "
      />
    </section>
    <section class="q-panel">
      <h2>{{ t("deliveries") }}</h2>
      <ResourceList
        :rows="records ?? []"
        :filters="deliveryFilters"
        :page-size="50"
        :placeholder="local('batch')"
        :search-text="
          (row) =>
            [
              row.summary,
              t(row.channel),
              row.instance ? '#' + row.instance : '',
              row.test ? t('channel_test') : '',
            ].join(' ')
        "
        :pending="pending"
        :error="recordError ? t(message(recordError)) : undefined"
      >
        <template #actions
          ><div class="toolbar">
            <ElButton v-if="deliveryBefore" @click="deliveryBefore = 0">{{
              t("latest")
            }}</ElButton>
            <ElButton
              v-if="!recordError && records?.length === 50"
              @click="deliveryBefore = records[49].id"
              >{{ t("older") }}</ElButton
            >
            <ElButton :disabled="refreshing" @click="reload()">{{
              t("refresh")
            }}</ElButton>
          </div></template
        >
        <template #default="{ rows }"
          ><table class="q-table">
            <thead>
              <tr>
                <th
                  v-for="key in ['time', 'channel', 'result', 'reason']"
                  :key="key"
                >
                  {{ t(key) }}
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in rows" :key="row.id">
                <td>{{ new Date(row.createdAt).toLocaleString(locale) }}</td>
                <td>
                  {{ t(row.channel) }}
                  {{ row.instance ? "#" + row.instance : "" }}
                  {{ row.test ? t("channel_test") : "" }}
                  <div>{{ row.summary }}</div>
                </td>
                <td :class="row.result">{{ t(row.result) }}</td>
                <td>
                  {{
                    row.suppression
                      ? t("suppress_" + row.suppression)
                      : row.reason
                        ? t(
                            row.result === "suppressed" &&
                              row.reason === "unavailable"
                              ? "delivery_mock"
                              : "delivery_" + row.reason,
                          )
                        : "—"
                  }}
                </td>
              </tr>
            </tbody>
          </table></template
        ></ResourceList
      >
    </section>
  </template>
</template>
<style scoped>
section + section {
  margin-top: var(--q-gap);
}
.toolbar {
  display: flex;
  justify-content: flex-end;
}
small {
  color: var(--el-color-primary);
  margin-inline-start: 12px;
}
.critical,
.failed {
  color: var(--el-color-danger);
}
.warning {
  color: var(--el-color-warning);
}
.recovered,
.success {
  color: var(--el-color-success);
}
td:first-child,
td:has(button) {
  white-space: nowrap;
}
</style>
