<script setup lang="ts">
import { ref, computed } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { ElButton } from "element-plus";
import { noticeText } from "./noticeText";
import { useI18n } from "vue-i18n";
import { channelKinds } from "./channelKinds";
import Channels from "./Channels.vue";
import Alerts from "./Alerts.vue";
import ResultList from "../../components/ResultList.vue";
import { request } from "../../api";
import { message, write } from "./session";
import type { paths } from "../../openapi";
type API = paths["/api/notifications"];
type Inbox =
  API["get"]["responses"][200]["content"]["application/json"]["data"];
type Deliveries =
  paths["/api/deliveries"]["get"]["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ admin: boolean }>();
const { t, locale } = useI18n();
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
async function mark(id: number, event: MouseEvent) {
  // 禁用按钮前将焦点放在同一格，异步刷新结束时保留用户的新焦点。
  const button = event.currentTarget;
  if (button instanceof HTMLElement && button === document.activeElement)
    button.closest("td")?.focus();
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
  <h2>
    {{ t("inbox") }}
    <small v-if="data && !error" role="status">{{
      t("unreadCount", { count: data.unread })
    }}</small>
  </h2>
  <p v-if="failure" role="alert">{{ t(failure) }}</p>
  <ResultList
    :pending="isPending"
    :error="error"
    :empty="!data?.items.length"
    :refreshing="busy || isFetching"
    @refresh="
      failure = '';
      refetch();
    "
  >
    <template #actions>
      <ElButton v-if="before" :disabled="busy" @click="before = 0">{{
        t("latest")
      }}</ElButton>
      <ElButton
        v-if="!error && data?.items.length === 50"
        :disabled="busy"
        @click="before = data.items[49].id"
        >{{ t("older") }}</ElButton
      >
    </template>
    <thead>
      <tr>
        <th>{{ t("time") }}</th>
        <th>{{ t("inbox") }}</th>
        <th>{{ t("operation") }}</th>
      </tr>
    </thead>
    <tbody>
      <tr v-for="row in data?.items" :key="row.id">
        <td>{{ new Date(row.createdAt).toLocaleString(locale) }}</td>
        <td>
          <strong v-if="!row.read">{{
            noticeText(row.content, t)
          }}</strong><template v-else>{{
            noticeText(row.content, t)
          }}</template>
        </td>
        <td tabindex="-1">
          <span v-if="row.read">{{ t("seen") }}</span><ElButton
            v-else
            :disabled="busy"
            @click="mark(row.id, $event)"
            >{{ t("markRead") }}</ElButton
          >
        </td>
      </tr>
    </tbody>
  </ResultList>
  <template v-if="admin">
    <Alerts />
    <Channels
      @tested="
        deliveryBefore = 0;
        reload();
      "
    />
    <h2>{{ t("deliveries") }}</h2>
    <ResultList
      :pending="pending"
      :error="recordError"
      :empty="!records?.length"
      :refreshing="refreshing"
      @refresh="reload()"
    >
      <template #actions>
        <ElButton v-if="deliveryBefore" @click="deliveryBefore = 0">{{
          t("latest")
        }}</ElButton>
        <ElButton
          v-if="!recordError && records?.length === 50"
          @click="deliveryBefore = records[49].id"
          >{{ t("older") }}</ElButton
        >
      </template>
      <thead>
        <tr>
          <th v-for="key in ['time', 'channel', 'result', 'reason']" :key="key">
            {{ t(key) }}
          </th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="row in records" :key="row.id">
          <td>{{ new Date(row.createdAt).toLocaleString(locale) }}</td>
          <td>
            {{ t(row.channel) }} {{ row.instance ? "#" + row.instance : "" }}
            {{ row.test ? t("channel_test") : "" }}
            <div>{{ row.summary }}</div>
          </td>
          <td>{{ t(row.result) }}</td>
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
    </ResultList>
  </template>
</template>
