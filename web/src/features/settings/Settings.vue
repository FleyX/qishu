<script setup lang="ts">
import { ref, computed, watch } from "vue";
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useI18n } from "vue-i18n";
import { ElButton, ElInput } from "element-plus";
import "element-plus/theme-chalk/el-input.css";
import { request, ApiError } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";

type API = paths["/api/settings"];
type Settings =
  API["get"]["responses"][200]["content"]["application/json"]["data"];
type Change = API["post"]["requestBody"]["content"]["application/json"];
type Status =
  API["post"]["responses"][200]["content"]["application/json"]["data"];
type Policy = Settings["policy"];
const fields = {
  failureLimit: 100,
  idleSeconds: 31536000,
  lifetimeSeconds: 31536000,
  historyLimit: 100,
};
const keys = Object.keys(fields) as (keyof Policy)[];
function valid(p: Policy) {
  return keys.every(
    (k) => Number.isInteger(p?.[k]) && p[k] >= 1 && p[k] <= fields[k],
  );
}
const { t, locale } = useI18n();
const client = useQueryClient();
const { data, error, isPending, isFetching, refetch } = useQuery({
  queryKey: ["settings"],
  gcTime: 0,
  refetchOnReconnect: false,
  retry: false,
  queryFn: async ({ signal }) => {
    const s = await request<Settings>("settings", { signal });
    if (
      !valid(s?.policy) ||
      typeof s.revision !== "string" ||
      typeof s.writable !== "boolean" ||
      !Array.isArray(s.history) ||
      s.history.some(
        (v) =>
          typeof v.id !== "string" ||
          !Number.isSafeInteger(v.createdAt) ||
          !valid(v.policy),
      )
    )
      throw new Error();
    return s;
  },
});
const base = ref<Settings>(),
  draft = ref<Policy>(),
  restore = ref(""),
  password = ref(""),
  target = ref(""),
  confirmed = ref(false),
  busy = ref(false),
  notice = ref("");
const conflict = computed(() => base.value?.revision !== data.value?.revision);
const staleRestore = computed(() => !!restore.value && conflict.value);
function reset() {
  base.value = data.value;
  draft.value = data.value && { ...data.value.policy };
  restore.value = "";
  notice.value = "";
  clear();
}
function clear() {
  password.value = "";
  target.value = "";
  confirmed.value = false;
}
watch(
  data,
  () => {
    if (!base.value) reset();
    else clear();
  },
  { immediate: true },
);
watch(draft, clear, { deep: true });
function select(v: Settings["history"][number]) {
  base.value = data.value;
  clear();
  restore.value = v.id;
  draft.value = { ...v.policy };
  notice.value = "";
}
function reason(e: unknown) {
  if (
    e instanceof ApiError &&
    ["settings_conflict", "settings_readonly", "settings_recovery"].includes(
      e.code,
    )
  )
    return e.code;
  const code = message(e);
  return code === "invalid_request" || code === "confirmation_required"
    ? "checkPolicy"
    : code;
}
async function save() {
  if (
    !base.value ||
    !data.value?.writable ||
    !draft.value ||
    busy.value ||
    staleRestore.value ||
    !confirmed.value
  )
    return;
  const body: Change = {
    revision: base.value.revision,
    confirmed: true,
    policy: draft.value,
    overwrite: conflict.value ? data.value.revision : undefined,
    ...(restore.value
      ? {
          restore: restore.value,
          confirmVersion: target.value,
          password: password.value,
        }
      : {}),
  };
  busy.value = true;
  notice.value = "";
  clear();
  try {
    const result = await request<Status>("settings", await write(body));
    if (result?.status !== "ok") throw new Error();
    base.value = undefined;
    await refetch();
    notice.value = "policySaved";
    await client.invalidateQueries({ queryKey: ["session"] });
  } catch (e) {
    notice.value = reason(e);
    if (
      [
        "settings_conflict",
        "settings_readonly",
        "settings_recovery",
        "forbidden",
        "unauthorized",
      ].includes(notice.value)
    )
      await refetch();
    if (["forbidden", "unauthorized"].includes(notice.value))
      await client.invalidateQueries({ queryKey: ["session"] });
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <section>
    <ElButton :disabled="busy || isFetching" @click="refetch()">{{
      t("refresh")
    }}</ElButton>
    <p v-if="isPending" role="status">{{ t("fetching") }}</p>
    <p v-else-if="error" role="alert">{{ t(reason(error)) }}</p>
    <template v-else-if="data && base && draft">
      <p v-if="!data.writable" role="alert">{{ t("settings_readonly") }}</p>
      <p v-else-if="staleRestore" role="alert">{{ t("previewAgain") }}</p>
      <p v-else-if="conflict" role="alert">{{ t("settings_conflict") }}</p>
      <p
        v-if="notice && !(conflict && notice === 'settings_conflict')"
        :role="notice === 'policySaved' ? 'status' : 'alert'"
      >
        {{ t(notice) }}
      </p>
      <form @submit.prevent="save">
        <table>
          <thead>
            <tr>
              <th>{{ t("settings") }}</th>
              <th>{{ t("baseline") }}</th>
              <th>{{ t("latestPolicy") }}</th>
              <th>{{ t("draftPolicy") }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="k in keys" :key="k">
              <th>
                <label :for="k">{{ t(k) }}</label>
              </th>
              <td>{{ base.policy[k] }}</td>
              <td>{{ data.policy[k] }}</td>
              <td>
                <ElInput
                  :id="k"
                  :model-value="draft[k]"
                  type="number"
                  required
                  :min="1"
                  :max="fields[k]"
                  :disabled="busy || !data.writable || !!restore"
                  @input="
                    draft[k] = Number($event);
                    notice = '';
                  "
                />
              </td>
            </tr>
          </tbody>
        </table>
        <template v-if="data.writable && !staleRestore">
          <p>{{ t("policyImpact") }}</p>
          <div v-if="restore" class="strong">
            <ElInput
              v-model="target"
              required
              :disabled="busy"
              autocomplete="off"
              :aria-label="t('versionCheck', { id: restore })"
              ><template #prepend>{{
                t("versionCheck", { id: restore })
              }}</template></ElInput
            >
            <ElInput
              v-model="password"
              required
              :disabled="busy"
              type="password"
              autocomplete="current-password"
              :placeholder="t('password')"
              :aria-label="t('password')"
            />
          </div>
          <label
            ><input
              v-model="confirmed"
              type="checkbox"
              required
              :disabled="busy"
            />{{ t(conflict ? "overwritePolicy" : "confirm") }}</label
          >
          <ElButton
            type="primary"
            native-type="submit"
            :loading="busy"
            :disabled="
              isFetching ||
              !confirmed ||
              !valid(draft) ||
              (!!restore && (target !== restore || !password))
            "
            >{{ t(restore ? "restoreSettings" : "savePolicy") }}</ElButton
          >
        </template>
        <ElButton :disabled="busy" @click="reset">{{
          t("discardPolicy")
        }}</ElButton>
      </form>
      <h3>{{ t("policyHistory") }}</h3>
      <p v-if="!data.history.length">{{ t("empty") }}</p>
      <table v-else>
        <thead>
          <tr>
            <th>{{ t("time") }}</th>
            <th v-for="k in keys" :key="k">{{ t(k) }}</th>
            <th>{{ t("operation") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="v in data.history" :key="v.id">
            <td>
              {{ new Date(v.createdAt).toLocaleString(locale) }} · {{ v.id }}
            </td>
            <td v-for="k in keys" :key="k">{{ v.policy[k] }}</td>
            <td>
              <ElButton :disabled="busy || !data.writable" @click="select(v)">{{
                t("previewPolicy")
              }}</ElButton>
            </td>
          </tr>
        </tbody>
      </table>
    </template>
  </section>
</template>
<style scoped>
section {
  max-width: 1040px;
}
table {
  width: 100%;
  border-collapse: collapse;
  background: var(--el-bg-color);
  margin: 12px 0;
}
th,
td {
  text-align: left;
  border-bottom: 1px solid var(--el-border-color-lighter);
  padding: 8px;
}
.strong {
  display: flex;
  gap: 12px;
  margin-bottom: 12px;
}
label {
  margin-right: 12px;
}
</style>
