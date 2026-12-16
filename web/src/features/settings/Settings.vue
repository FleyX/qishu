<script setup lang="ts">
import { settingsMessages } from "./settingsMessages";
import Backup from "./Backup.vue";
import { ref, computed, watch, onUnmounted } from "vue";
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
type Access = NonNullable<Settings["access"]>;
type Pending = NonNullable<Settings["pending"]>;
const accessKeys = ["listen", "trustedNetworks", "trustedProxies"] as const;
function display(a?: Access) {
  return {
    listen: a?.listen ?? "",
    trustedNetworks: a?.trustedNetworks.join(", ") ?? "",
    trustedProxies: a?.trustedProxies.join(", ") ?? "",
  };
}
function prefixes(s: string) {
  return s.trim() ? s.trim().split(/[,\s]+/) : [];
}
function validAccess(a: Access) {
  return (
    typeof a?.listen === "string" &&
    !!a.listen &&
    [a.trustedNetworks, a.trustedProxies].every(
      (list) => Array.isArray(list) && list.every((v) => typeof v === "string"),
    )
  );
}
function validPending(p: Pending) {
  return (
    !!p?.id &&
    typeof p.id === "string" &&
    Number.isInteger(p.seconds) &&
    p.seconds >= 0 &&
    p.seconds <= 120 &&
    validAccess(p.access) &&
    valid(p.policy)
  );
}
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
const { t: local } = useI18n({ messages: settingsMessages });
const editor = ref<HTMLElement>();
const client = useQueryClient();
const { data, error, isPending, isFetching, refetch } = useQuery({
  queryKey: ["settings"],
  gcTime: 0,
  refetchOnReconnect: true,
  retry: false,
  queryFn: async ({ signal }) => {
    const s = await request<Settings>("settings", { signal });
    if (
      !valid(s?.policy) ||
      (s.access && !validAccess(s.access)) ||
      (s.pending && !validPending(s.pending)) ||
      typeof s.revision !== "string" ||
      typeof s.writable !== "boolean" ||
      !Array.isArray(s.history) ||
      s.history.some(
        (v) =>
          typeof v.id !== "string" ||
          !Number.isSafeInteger(v.createdAt) ||
          !valid(v.policy) ||
          (v.access && !validAccess(v.access)),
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
const access = ref(display());
const proposed = computed<Access>(() => ({
  listen: access.value.listen.trim(),
  trustedNetworks: prefixes(access.value.trustedNetworks),
  trustedProxies: prefixes(access.value.trustedProxies),
}));
const changed = computed(
  () =>
    !!data.value?.access &&
    accessKeys.some(
      (k) => display(proposed.value)[k] !== display(data.value?.access)[k],
    ),
);
const strongTarget = computed(
  () => restore.value || (changed.value ? proposed.value.listen : ""),
);
const pending = ref<Pending>();
const seconds = ref(0);
let timer: number | undefined;
function show(p?: Pending) {
  window.clearInterval(timer);
  pending.value = p;
  if (!p) return;
  const end = Date.now() + 1000 * p.seconds;
  seconds.value = p.seconds;
  timer = window.setInterval(() => {
    seconds.value = Math.max(0, Math.ceil((end - Date.now()) / 1000));
    if (!seconds.value) window.clearInterval(timer);
  }, 500);
}
onUnmounted(() => window.clearInterval(timer));
const path = computed(() => {
  const a = pending.value?.access;
  if (!a) return "";
  if (a.trustedProxies.length) return location.origin + "/settings";
  const fromProxy = !!data.value?.access?.trustedProxies.length;
  if (fromProxy && /^(?:0\.0\.0\.0|\[::\]):/.test(a.listen)) return "";
  const addr = a.listen.replace(
    /^(?:0\.0\.0\.0|\[::\]):/,
    location.hostname + ":",
  );
  return (fromProxy ? "https:" : location.protocol) + "//" + addr + "/settings";
});
async function keep() {
  if (!pending.value || busy.value || !seconds.value) return;
  busy.value = true;
  try {
    const body: paths["/api/settings/confirm"]["post"]["requestBody"]["content"]["application/json"] =
      { id: pending.value.id };
    const result = await request<Status>("settings/confirm", await write(body));
    if (result?.status !== "ok") throw new Error();
    show();
    base.value = undefined;
    await refetch();
    notice.value = "policySaved";
    await client.invalidateQueries({ queryKey: ["session"] });
  } catch (e) {
    notice.value = reason(e);
    await refetch();
  } finally {
    busy.value = false;
  }
}
const conflict = computed(() => base.value?.revision !== data.value?.revision);
const staleRestore = computed(() => !!restore.value && conflict.value);
function reset() {
  base.value = data.value;
  access.value = display(data.value?.access);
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
    show(data.value?.pending);
    if (!base.value) reset();
    else clear();
  },
  { immediate: true },
);
watch([draft, access], clear, { deep: true });
function select(v: Settings["history"][number]) {
  base.value = data.value;
  clear();
  restore.value = v.id;
  editor.value?.focus();
  access.value = display(v.access ?? data.value?.access);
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
type ExportData =
  paths["/api/settings/export"]["get"]["responses"][200]["content"]["application/json"]["data"];
const exporting = ref(false);
const exportError = ref("");
const controller = new AbortController();
onUnmounted(() => controller.abort());

function within(value: number, min: number, max: number) {
  return Number.isInteger(value) && value >= min && value <= max;
}

async function downloadSettings() {
  if (exporting.value) return;
  exporting.value = true;
  exportError.value = "";
  try {
    const file = await request<ExportData>("settings/export", {
      signal: controller.signal,
    });
    if (controller.signal.aborted) return;
    const sampling = file?.sampling;
    if (
      file?.version !== 1 ||
      Object.keys(file).length !== 3 ||
      !valid(file.policy) ||
      Object.keys(file.policy).length !== 4 ||
      !within(sampling?.activeSeconds, 5, 30) ||
      !within(sampling.idleSeconds, 60, 600) ||
      !within(sampling.retentionDays, 1, 365) ||
      typeof sampling.historyDisabled !== "boolean" ||
      Object.keys(sampling).length !== 4
    )
      throw new Error();
    const link = document.createElement("a");
    link.download = "qishu-settings-v1.json";
    link.href = URL.createObjectURL(
      new Blob([JSON.stringify(file, null, 2)], { type: "application/json" }),
    );
    try {
      link.click();
    } finally {
      setTimeout(() => URL.revokeObjectURL(link.href), 1000);
    }
  } catch (e) {
    exportError.value = reason(e);
    if (["forbidden", "unauthorized"].includes(exportError.value))
      await client.invalidateQueries({ queryKey: ["session"] });
  } finally {
    exporting.value = false;
  }
}

async function save() {
  if (
    !base.value ||
    !data.value?.writable ||
    !draft.value ||
    busy.value ||
    staleRestore.value ||
    !confirmed.value ||
    ((changed.value || restore.value) &&
      (!strongTarget.value ||
        target.value !== strongTarget.value ||
        !password.value))
  )
    return;
  const body: Change = {
    revision: base.value.revision,
    confirmed: true,
    policy: draft.value,
    overwrite: conflict.value ? data.value.revision : undefined,
    ...(changed.value
      ? {
          access: proposed.value,
          confirmListen: proposed.value.listen,
          password: password.value,
        }
      : {}),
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
    if (
      result?.status === "pending" &&
      result.pending &&
      validPending(result.pending)
    ) {
      show(result.pending);
      return;
    }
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
  <section class="settings">
    <ElButton :disabled="busy || isFetching" @click="refetch()">{{
      t("refresh")
    }}</ElButton>
    <p v-if="isPending" role="status">{{ t("fetching") }}</p>
    <p
      v-else-if="
        error && !(pending && error instanceof ApiError && error.status === 0)
      "
      role="alert"
    >
      {{ t(reason(error)) }}
    </p>
    <template v-else-if="data && base && draft">
      <section v-if="pending" class="q-panel">
        <p>{{ local("rollback") }}</p>
        <h3>{{ t("pendingAccess") }}</h3>
        <p role="status">
          {{ t(seconds ? "remainingAccess" : "expiredAccess", { seconds }) }}
        </p>
        <p v-if="pending.access.trustedProxies.length">{{ t("proxyPath") }}</p>
        <a v-if="path" :href="path" target="_blank" rel="noopener noreferrer">{{
          path
        }}</a>
        <p v-else>
          {{
            t("directPath", { port: pending.access.listen.split(":").at(-1) })
          }}
        </p>
        <p v-for="k in accessKeys" :key="k">
          {{ t(k) }} · {{ display(pending.access)[k] || t("defaultAccess") }}
        </p>
        <p v-for="k in keys" :key="k">{{ t(k) }} · {{ pending.policy[k] }}</p>
        <ElButton
          v-if="data.pending?.id === pending.id"
          type="primary"
          :disabled="!seconds || busy"
          @click="keep"
          >{{ t("confirmAccess") }}</ElButton
        >
        <p v-if="notice" role="alert">{{ t(notice) }}</p>
      </section>
      <template v-else>
        <p v-if="!data.writable" role="alert">{{ t("settings_readonly") }}</p>
        <p v-else-if="staleRestore" role="alert">{{ t("previewAgain") }}</p>
        <p v-else-if="conflict" role="alert">{{ t("settings_conflict") }}</p>
        <p
          v-if="notice && !(conflict && notice === 'settings_conflict')"
          :role="notice === 'policySaved' ? 'status' : 'alert'"
        >
          {{ t(notice) }}
        </p>
        <form @submit.prevent="save" ref="editor" tabindex="-1">
          <div class="q-grid">
            <section class="q-panel">
              <h2>{{ local("policy") }}</h2>
              <table class="q-table">
                <thead>
                  <tr>
                    <th>{{ t("settings") }}</th>
                    <th>{{ t("baseline") }}</th>
                    <th>{{ t("latestPolicy") }}</th>
                    <th>{{ t("draftPolicy") }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="k in keys" :data-search-target="k" :key="k">
                    <th>
                      <label :for="k">{{ t(k) }}</label>
                      <small v-if="draft[k] !== data.policy[k]">{{
                        local("modified")
                      }}</small>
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
              <p>{{ t("policyImpact") }}</p>
            </section>
            <section v-if="data.access" class="q-panel">
              <h2>{{ local("access") }}</h2>
              <div
                class="access"
                v-for="k in accessKeys"
                :key="k"
                :data-search-target="k"
              >
                <label :for="k"
                  >{{ t(k) }}
                  <small
                    v-if="display(proposed)[k] !== display(data.access)[k]"
                    >{{ local("modified") }}</small
                  ></label
                >
                <ElInput
                  :id="k"
                  v-model="access[k]"
                  :required="k === 'listen'"
                  :disabled="busy || !data.writable || !!restore"
                />
                <div>
                  {{ t("baseline") }} ·
                  {{ display(base.access)[k] || t("defaultAccess") }}　{{
                    t("latestPolicy")
                  }}
                  · {{ display(data.access)[k] || t("defaultAccess") }}
                </div>
              </div>
              <p>{{ t("accessImpact") }}</p>
            </section>
          </div>
          <div class="controls">
            <template v-if="data.writable && !staleRestore">
              <div v-if="restore || changed" class="strong">
                <ElInput
                  v-model="target"
                  required
                  :disabled="busy"
                  autocomplete="off"
                  :aria-label="
                    t(restore ? 'versionCheck' : 'listenCheck', {
                      id: strongTarget,
                    })
                  "
                  ><template #prepend>{{
                    t(restore ? "versionCheck" : "listenCheck", {
                      id: strongTarget,
                    })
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
                  ((!!restore || changed) &&
                    (!strongTarget || target !== strongTarget || !password))
                "
                >{{ t(restore ? "restoreSettings" : "savePolicy") }}</ElButton
              >
            </template>
            <ElButton :disabled="busy" @click="reset">{{
              t("discardPolicy")
            }}</ElButton>
          </div>
        </form>
        <h3>{{ t("policyHistory") }}</h3>
        <p v-if="!data.history.length">{{ t("empty") }}</p>
        <table v-else class="q-table">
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
                <ElButton
                  :disabled="busy || !data.writable"
                  @click="select(v)"
                  >{{ t("previewPolicy") }}</ElButton
                >
              </td>
            </tr>
          </tbody>
        </table>
        <div class="q-grid">
          <section class="q-panel">
            <h2>{{ t("settings_export") }}</h2>
            <p>{{ t("exportScope") }}</p>
            <ElButton
              :loading="exporting"
              :disabled="busy || isFetching"
              @click="downloadSettings"
              >{{ t("downloadSettings") }}</ElButton
            >
            <p v-if="exportError" role="alert">{{ t(exportError) }}</p>
          </section>
          <section class="q-panel">
            <h2>{{ local("recovery") }}</h2>
            <p>{{ local("verify") }}</p>
            <p>{{ local("reconcile") }}</p>
          </section>
        </div>
        <Backup />
      </template>
    </template>
  </section>
</template>
<style scoped>
.settings {
  max-width: 1480px;
  overflow-wrap: anywhere;
}
.q-grid {
  margin-top: var(--q-gap);
  grid-template-columns: repeat(2, minmax(0, 1fr));
}
p {
  margin: 10px 0 0;
  color: var(--el-text-color-regular);
}
p[role="alert"] {
  color: var(--el-color-danger);
}
small {
  color: var(--el-color-primary);
  margin-inline-start: 6px;
}
.access {
  display: grid;
  grid-template-columns: minmax(120px, 38%) 1fr;
  align-items: center;
  gap: 2px 8px;
  margin-block: 8px;
}
.access div:last-child {
  grid-column: 1/-1;
  font-size: 12px;
  color: var(--el-text-color-regular);
}
form .q-table th,
form .q-table td {
  padding: 8px;
}
form td:last-child {
  width: 27%;
}
.controls,
.strong {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
  margin-top: 12px;
}
.controls .el-button {
  margin: 0;
}
.strong {
  flex-basis: 100%;
  margin-top: 0;
}
.strong .el-input {
  max-width: 710px;
}
.strong :deep(.el-input-group__prepend) {
  white-space: normal;
  max-width: 400px;
}
.q-panel .el-button {
  margin-top: 12px;
}
</style>
