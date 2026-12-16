<script setup lang="ts">
import { externalKinds } from "./channelKinds";
import { ref, computed, watch } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { ElButton, ElInput, ElDialog } from "element-plus";
import "element-plus/theme-chalk/el-dialog.css";
import "element-plus/theme-chalk/el-input.css";
import { useI18n } from "vue-i18n";
import ResourceList from "../../components/ResourceList.vue";
import { notificationMessages } from "./notificationMessages";
import { request } from "../../api";
import { message, write } from "./session";
import type { paths } from "../../openapi";
type API = paths["/api/channels"];
type Rows = API["get"]["responses"][200]["content"]["application/json"]["data"];
type Change = API["post"]["requestBody"]["content"]["application/json"];
type Outcome =
  API["post"]["responses"][200]["content"]["application/json"]["data"];
const { t } = useI18n();
const { t: local } = useI18n({ messages: notificationMessages });
const filters = computed(() => [
  {
    key: "channel",
    label: t("channel"),
    options: externalKinds.map((value) => ({ value, label: t(value) })),
    matches: (row: Rows[number], value: string) => row.kind === value,
  },
  {
    key: "status",
    label: t("status"),
    options: ["enabled", "disabled"].map((value) => ({
      value,
      label: t(value),
    })),
    matches: (row: Rows[number], value: string) =>
      row.enabled === (value === "enabled"),
  },
]);
const emit = defineEmits<{ tested: [] }>();
const { data, error, isPending, isFetching, refetch } = useQuery({
  queryKey: ["channels"],
  retry: false,
  gcTime: 0,
  refetchOnReconnect: false,
  queryFn: async ({ signal }) => {
    const rows = await request<Rows>("channels", { signal });
    if (
      !Array.isArray(rows) ||
      rows.some(
        (r) =>
          !Number.isSafeInteger(r.id) ||
          !externalKinds.includes(r.kind) ||
          typeof r.enabled !== "boolean",
      )
    )
      throw new Error();
    return rows;
  },
});
const draft = ref<Change>({ action: "create" }),
  open = ref(false),
  busy = ref(false),
  failure = ref(""),
  outcome = ref<Outcome>();
watch(error, (e) => {
  if (e) {
    open.value = false;
    draft.value = { action: "create" };
    outcome.value = undefined;
  }
});
function begin(change: Change) {
  draft.value = change;
  failure.value = "";
  outcome.value = undefined;
  open.value = true;
}
async function submit() {
  if (busy.value) return;
  busy.value = true;
  failure.value = "";
  const trial = draft.value.action === "test";
  try {
    const result = await request<Outcome>("channels", await write(draft.value));
    if (
      !Number.isSafeInteger(result?.id) ||
      !["success", "failed", "suppressed"].includes(result.result) ||
      !["", "timeout", "rejected", "unavailable"].includes(result.reason)
    )
      throw new Error();
    outcome.value = result;
    open.value = false;
  } catch (e) {
    failure.value = message(e);
  } finally {
    if (trial) emit("tested");
    await refetch();
    busy.value = false;
  }
}
</script>
<template>
  <h2>{{ t("channels") }}</h2>
  <p>{{ t("channelHint") }}</p>
  <p v-if="outcome && !error" role="status">
    #{{ outcome.id }} · {{ t(outcome.result) }}
    {{
      outcome.reason
        ? t(
            outcome.result === "suppressed" && outcome.reason === "unavailable"
              ? "delivery_mock"
              : "delivery_" + outcome.reason,
          )
        : ""
    }}
  </p>
  <p v-if="outcome?.result === 'failed' && !error" role="alert">
    {{ local("troubleshoot") }}
  </p>
  <ResourceList
    :rows="data ?? []"
    :search-text="(row) => t(row.kind) + ' #' + row.id"
    :filters="filters"
    :pending="isPending"
    :error="error ? t(message(error)) : undefined"
  >
    <template #actions
      ><div class="actions">
        <ElButton
          v-for="kind in externalKinds"
          :key="kind"
          :disabled="busy || !!error || isPending"
          @click="begin({ action: 'create', kind })"
          >{{ t("channel_create") }} · {{ t(kind) }}</ElButton
        >
        <ElButton :disabled="isFetching || busy" @click="refetch()">{{
          t("refresh")
        }}</ElButton>
      </div></template
    >
    <template #default="{ rows }"
      ><table class="q-table">
        <thead>
          <tr>
            <th>{{ t("channel") }}</th>
            <th>{{ t("status") }}</th>
            <th>{{ t("operation") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in rows" :key="row.id">
            <td>{{ t(row.kind) }} #{{ row.id }}</td>
            <td>{{ t(row.enabled ? "enabled" : "disabled") }}</td>
            <td>
              <ElButton
                v-for="action in [
                  row.enabled ? 'disable' : 'enable',
                  'test',
                  'delete',
                ] as const"
                :key="action"
                :disabled="busy"
                @click="begin({ action, id: row.id, confirmed: true })"
                >{{ t("channel_" + action) }}</ElButton
              >
            </td>
          </tr>
        </tbody>
      </table></template
    ></ResourceList
  >
  <ElDialog
    v-model="open"
    width="480px"
    :title="
      t('channel_' + draft.action) +
      ' · ' +
      (draft.kind ? t(draft.kind) : '#' + draft.id)
    "
    destroy-on-close
    :close-on-click-modal="false"
    :close-on-press-escape="!busy"
    :show-close="!busy"
    @closed="draft = { action: 'create' }"
  >
    <form autocomplete="off" @submit.prevent="submit">
      <template v-if="draft.action === 'create'">
        <label
          >{{
            t(
              draft.kind === "smtp"
                ? "channelHost"
                : draft.kind === "telegram"
                  ? "telegramURL"
                  : draft.kind === "bark"
                    ? "barkURL"
                    : "channelURL",
            )
          }}<ElInput
            v-model="draft.endpoint"
            :type="draft.kind === 'smtp' ? 'text' : 'password'"
            required
            autocomplete="new-password"
        /></label>
        <template v-if="draft.kind === 'smtp'">
          <label
            >{{ t("channelFrom")
            }}<ElInput v-model="draft.sender" type="email" required
          /></label>
          <label
            >{{ t("channelTo")
            }}<ElInput v-model="draft.recipient" type="email" required
          /></label>
          <label
            >{{ t("channelUser")
            }}<ElInput v-model="draft.username" :required="!!draft.secret"
          /></label>
        </template>
        <label v-if="draft.kind === 'telegram'"
          >{{ t("telegramChat") }}<ElInput v-model="draft.recipient" required
        /></label>
        <label
          v-if="
            draft.kind === 'smtp' ||
            draft.kind === 'webhook' ||
            draft.kind === 'bark'
          "
          >{{
            t(
              draft.kind === "smtp"
                ? "channelPassword"
                : draft.kind === "bark"
                  ? "barkKey"
                  : "channelToken",
            )
          }}<ElInput
            v-model="draft.secret"
            type="password"
            autocomplete="new-password"
            :required="draft.kind === 'bark' || !!draft.username"
        /></label>
      </template>
      <p v-else>{{ t("impact_" + draft.action) }}</p>
      <p v-if="failure" role="alert">
        {{ t(failure) }} {{ local("troubleshoot") }}
      </p>
      <ElButton :disabled="busy" @click="open = false">{{
        t("cancel")
      }}</ElButton>
      <ElButton native-type="submit" type="primary" :loading="busy">{{
        t("channel_" + draft.action)
      }}</ElButton>
    </form></ElDialog
  >
</template>
<style scoped>
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.actions .el-button {
  margin-left: 0;
}
label {
  display: block;
  margin-bottom: 14px;
}
</style>
