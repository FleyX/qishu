<script setup lang="ts">
import { computed, ref, watch, onUnmounted } from "vue";
import { useI18n } from "vue-i18n";
import { useQuery } from "@tanstack/vue-query";
import {
  ElButton,
  ElDialog,
  ElInput,
  ElSelect,
  ElOption,
  ElCheckbox,
} from "element-plus";
import "element-plus/theme-chalk/el-dialog.css";
import "element-plus/theme-chalk/el-input.css";
import "element-plus/theme-chalk/el-select.css";
import "element-plus/theme-chalk/el-checkbox.css";
import { request, ApiError } from "../../api";
import { message, write } from "../auth/session";
import SambaAccount from "./SambaAccount.vue";
import type { paths } from "../../openapi";

type Endpoint = paths["/api/identities"]["post"];
type Query = Endpoint["requestBody"]["content"]["application/json"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
type User = NonNullable<Result["users"]>[number];
const props = defineProps<{ admin: boolean; groups: boolean }>();
const { t } = useI18n();
async function send(q: Query) {
  return request<Result>("identities", await write(q));
}
const { data, error, isFetching, refetch } = useQuery({
  queryKey: ["identities", () => props.admin],
  gcTime: 0,
  retry: false,
  queryFn: async () => {
    const list = await send({ action: "list" });
    if (list.code !== "ok" || !list.users || !list.groups) throw new Error();
    return list;
  },
});
const draft = ref<Query>(),
  preview = ref<Result>(),
  report = ref<Result>();
const confirm = ref(""),
  password = ref(""),
  problem = ref(""),
  number = ref(""),
  busy = ref(false);
const available = computed(
  () => data.value?.groups?.filter((g) => !g.reason) ?? [],
);
function reset() {
  draft.value = undefined;
  preview.value = undefined;
  password.value = "";
  confirm.value = "";
  number.value = "";
  problem.value = "";
  blockers.value = [];
}
watch(
  () => [props.admin, props.groups],
  () => {
    reset();
    report.value = undefined;
  },
);
onUnmounted(reset);
function edit(u?: User) {
  reset();
  report.value = undefined;
  draft.value = u
    ? {
        action: "membership",
        name: u.name,
        id: u.id,
        primary: u.primary,
        extra: [...u.extra],
      }
    : props.groups
      ? { action: "group" }
      : { action: "user", extra: [], login: false, home: false };
}
const editingGroups = computed(
  () => draft.value?.action === "membership" || draft.value?.action === "user",
);
const blockers = ref<string[]>([]);
function access(action: Query["action"], u: Pick<User, "name" | "id">) {
  reset();
  report.value = undefined;
  draft.value = { action, name: u.name, id: u.id };
}
function login(u: User) {
  if (["/bin/bash", "/bin/sh"].includes(u.shell ?? "")) return "open";
  if (
    ["/bin/false", "/usr/sbin/nologin", "/sbin/nologin"].includes(u.shell ?? "")
  )
    return "closed";
  return "unknown";
}
function accessActions(u: User) {
  const list: Query["action"][] = [];
  if (u.passwordState === "locked") list.push("unlockPassword");
  if (u.passwordState === "set") list.push("lockPassword");
  if (u.passwordState && u.passwordState !== "unknown")
    list.push("resetPassword");
  if (login(u) === "open") list.push("disableLogin");
  if (login(u) === "closed") list.push("enableLogin");
  list.push("deleteUser");
  return list;
}
async function submit() {
  const d = draft.value;
  if (!d || busy.value || !props.admin) return;
  if (d.action === "resetPassword") {
    const p = d.linuxPassword ?? "";
    const n = new TextEncoder().encode(p).length;
    if (n < 8 || n > 128 || /[\r\n:]/.test(p)) {
      problem.value = "li_passwordRules";
      return;
    }
  }
  const q = { ...d };
  if (number.value) q.id = Number(number.value);
  const applying = !!preview.value;
  if (applying) {
    if (!preview.value?.ticket || !password.value || confirm.value !== q.name)
      return;
    q.ticket = preview.value.ticket;
    q.password = password.value;
    q.confirmTarget = confirm.value;
  }
  password.value = "";
  blockers.value = [];
  busy.value = true;
  problem.value = "";
  try {
    const r = await send(q);
    if (d !== draft.value) return;
    if (r.code === "preview" && r.ticket && !applying) {
      preview.value = r;
      return;
    }
    if (applying && ["ok", "partial", "failed", "unknown"].includes(r.code)) {
      report.value = r;
      reset();
      await refetch();
      return;
    }
    preview.value = undefined;
    confirm.value = "";
    blockers.value = r.tasks ?? [];
    problem.value = "li_" + r.code;
  } catch (e) {
    if (d !== draft.value) return;
    if (
      applying &&
      (!(e instanceof ApiError) ||
        e.status === 0 ||
        e.status >= 500 ||
        e.code === "invalid_response")
    ) {
      report.value = { code: "unknown" };
      reset();
      await refetch();
      return;
    }
    problem.value = message(e);
  } finally {
    busy.value = false;
  }
}
function names(items?: string[]) {
  return items?.join(", ") || "—";
}
function fields(items: string[]) {
  return names(items.map((i) => t("li_" + i)));
}
</script>
<template>
  <section class="identities">
    <div class="toolbar">
      <span>{{ t("li_note") }}</span>
      <ElButton :loading="isFetching" @click="refetch()">{{
        t("refresh")
      }}</ElButton>
      <ElButton v-if="admin && data && !error" type="primary" @click="edit()">{{
        t(groups ? "identity_group" : "identity_user")
      }}</ElButton>
    </div>
    <div v-if="report" role="status">
      <strong>{{ t("li_" + report.code) }}</strong>
      <p v-if="report.applied?.length">
        {{ t("li_applied") }} {{ fields(report.applied) }}
      </p>
      <p v-if="report.missing?.length">
        {{ t("li_missing") }} {{ fields(report.missing) }}
      </p>
    </div>
    <p v-if="error" role="alert">{{ t(message(error)) }}</p>
    <p v-else-if="!data">{{ t("li_loading") }}</p>
    <p v-else-if="!(groups ? data.groups : data.users)?.length">
      {{ t("li_empty") }}
    </p>
    <table v-else-if="groups">
      <thead>
        <tr>
          <th>{{ t("li_group") }}</th>
          <th>GID</th>
          <th>{{ t("li_primaryMembers") }}</th>
          <th>{{ t("li_extraMembers") }}</th>
          <th v-if="admin">{{ t("li_status") }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="(g, i) in data.groups" :data-search-target="g.name" :key="i">
          <td>{{ g.name }}</td>
          <td>{{ g.id }}</td>
          <td>
            {{
              names(
                data.users?.filter((u) => u.gid === g.id).map((u) => u.name),
              )
            }}
          </td>
          <td>{{ names(g.members) }}</td>
          <td v-if="admin">
            {{ t("li_" + (g.reason || "ordinary")) }}
            <ElButton
              v-if="!g.reason"
              link
              type="danger"
              :aria-label="t('identity_deleteGroup') + ' ' + g.name"
              @click="access('deleteGroup', g)"
              >{{ t("identity_deleteGroup") }}</ElButton
            >
          </td>
        </tr>
      </tbody>
    </table>
    <table v-else>
      <thead>
        <tr>
          <th>{{ t("li_user") }}</th>
          <th>UID</th>
          <th>{{ t("li_primary") }} · GID</th>
          <th>{{ t("li_extra") }}</th>
          <th v-if="admin">{{ t("li_directory") }} · Shell</th>
          <th v-if="admin">{{ t("li_status") }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="(u, i) in data.users" :data-search-target="u.name" :key="i">
          <td>{{ u.name }}</td>
          <td>{{ u.id }}</td>
          <td>{{ u.primary || "—" }} · {{ u.gid }}</td>
          <td>{{ names(u.extra) }}</td>
          <td v-if="admin">
            {{ u.directory }}<br />{{ u.shell }}
            <div>{{ t("li_password_" + (u.passwordState ?? "unknown")) }}</div>
            <div>{{ t("li_login_" + login(u)) }}</div>
          </td>
          <td v-if="admin">
            <span v-if="u.reason">{{ t("li_" + u.reason) }}</span><ElButton
              v-else
              link
              type="primary"
              :aria-label="t('identity_membership') + ' ' + u.name"
              @click="edit(u)"
              >{{ t("identity_membership") }}</ElButton
            >
            <div v-if="!u.reason" class="access">
              <ElButton
                v-for="action in accessActions(u)"
                :key="action"
                link
                :type="action === 'deleteUser' ? 'danger' : 'primary'"
                :aria-label="t('identity_' + action) + ' ' + u.name"
                @click="access(action, u)"
                >{{ t("identity_" + action) }}</ElButton
              >
            </div>
            <SambaAccount
              v-if="!u.reason"
              :key="u.name"
              :user="u"
              @refresh="refetch()"
            />
          </td>
        </tr>
      </tbody>
    </table>
    <ElDialog
      v-if="draft && admin"
      :model-value="true"
      :title="t('identity_' + draft.action)"
      width="520px"
      :close-on-click-modal="false"
      :close-on-press-escape="!busy"
      :show-close="!busy"
      @close="reset"
    >
      <form @submit.prevent="submit">
        <template v-if="!preview">
          <p v-if="draft.id">
            {{ draft.name }} · {{ groups ? "GID" : "UID" }} {{ draft.id }}
          </p>
          <template v-else>
            <label
              >{{ t(groups ? "li_group" : "li_user")
              }}<ElInput
                v-model="draft.name"
                required
                pattern="[a-z_][a-z0-9_\-]{0,30}"
                :disabled="busy"
            /></label>
            <label
              >{{ groups ? "GID" : "UID"
              }}<ElInput
                v-model="number"
                :placeholder="t('li_auto')"
                type="number"
                min="1000"
                max="60000"
                :disabled="busy"
            /></label>
          </template>
          <label v-if="draft.action === 'resetPassword'"
            >{{ t("li_passwordRules") }}
            <ElInput
              required
              type="password"
              autocomplete="new-password"
              v-model="draft.linuxPassword"
              :disabled="busy"
          /></label>
          <template v-if="editingGroups">
            <p v-if="!available.length">{{ t("li_needGroup") }}</p>
            <label
              >{{ t("li_primary")
              }}<ElSelect
                v-model="draft.primary"
                :disabled="busy"
                @change="
                  draft.extra = draft.extra?.filter((v) => v !== draft?.primary)
                "
                ><ElOption
                  v-for="g in available"
                  :key="g.name"
                  :value="g.name" /></ElSelect
            ></label>
            <label
              >{{ t("li_extra")
              }}<ElSelect v-model="draft.extra" multiple :disabled="busy"
                ><ElOption
                  v-for="g in available"
                  :key="g.name"
                  :value="g.name"
                  :disabled="g.name === draft.primary" /></ElSelect
            ></label>
            <template v-if="draft.action === 'user'">
              <ElCheckbox v-model="draft.login" :disabled="busy">{{
                t("li_login")
              }}</ElCheckbox>
              <ElCheckbox v-model="draft.home" :disabled="busy">{{
                t("li_home")
              }}</ElCheckbox>
              <p>{{ t("li_default") }}</p>
            </template>
          </template>
        </template>
        <template v-else>
          <strong
            >{{ draft.name }} · {{ groups ? "GID" : "UID" }}
            {{ preview.id }}</strong
          >
          <p v-if="preview.reuse" role="alert">{{ t("li_reuse") }}</p>
          <template v-if="editingGroups">
            <p>
              {{ t("li_primary") }} {{ preview.previous || "—" }} →
              {{ draft.primary }}
            </p>
            <p>
              {{ t("li_extra") }} {{ names(preview.previousExtra) }} →
              {{ names(draft.extra) }}
            </p>
            <template v-if="draft.action === 'membership'">
              <p>{{ t("li_tasks") }} {{ names(preview.tasks) }}</p>
              <p>{{ t("li_impact") }}</p>
            </template>
            <p v-else>
              {{ draft.login ? "/bin/bash" : "/usr/sbin/nologin" }} ·
              {{ draft.home ? "/home/" + draft.name : t("li_noHome") }} ·
              {{ t("li_locked") }}
            </p>
          </template>
          <label
            >{{ t("li_target", { name: draft.name })
            }}<ElInput v-model="confirm" autocomplete="off" :disabled="busy"
          /></label>
          <label
            >{{ t("editor_password")
            }}<ElInput
              v-model="password"
              type="password"
              autocomplete="current-password"
              :disabled="busy"
          /></label>
        </template>
        <p
          v-if="draft.action === 'deleteGroup' || draft.action === 'deleteUser'"
        >
          {{ t("li_keep") }}
        </p>
        <p v-else-if="draft.action === 'resetPassword'">{{ t("li_reset") }}</p>
        <p v-else-if="!editingGroups && !groups">{{ t("li_accessNote") }}</p>
        <p v-if="problem" role="alert">
          {{ t(problem) }} {{ blockers.join(", ") }}
        </p>
        <div class="actions">
          <ElButton :disabled="busy" @click="reset">{{ t("cancel") }}</ElButton>
          <ElButton
            type="primary"
            native-type="submit"
            :loading="busy"
            :disabled="
              !draft.name ||
              (editingGroups && !draft.primary) ||
              (!!preview && (!password || confirm !== draft.name))
            "
            >{{ t(preview ? "li_apply" : "li_preview") }}</ElButton
          >
        </div>
      </form>
    </ElDialog>
  </section>
</template>
<style scoped>
.toolbar,
.actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  margin-bottom: 16px;
}
.toolbar span {
  flex: 1;
  color: var(--el-text-color-secondary);
}
.access {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  max-width: 220px;
}
.access .el-button {
  margin: 0;
}
table {
  width: 100%;
  border-collapse: collapse;
  text-align: left;
  font-size: 14px;
}
td,
th {
  padding: 12px 8px;
  border-bottom: 1px solid var(--el-border-color-lighter);
  overflow-wrap: anywhere;
}
th {
  color: var(--el-text-color-secondary);
}
label {
  display: block;
  margin-bottom: 14px;
  line-height: 1.8;
}
.actions {
  margin-top: 20px;
}
[role="alert"] {
  color: var(--el-color-danger);
}
</style>
