<script setup lang="ts">
import { computed, ref, watch, onUnmounted } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { useI18n } from "vue-i18n";
import { ElButton, ElDialog, ElInput, ElSelect, ElOption } from "element-plus";
import "element-plus/theme-chalk/el-dialog.css";
import "element-plus/theme-chalk/el-input.css";
import "element-plus/theme-chalk/el-select.css";
import { ApiError, request } from "../../api";
import { message, write } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/remotes"]["post"];
type Query = Endpoint["requestBody"]["content"]["application/json"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Item = Result["items"][number];
const props = defineProps<{ admin: boolean }>();
const { t } = useI18n();
const providers = ["s3", "webdav", "sftp", "onedrive", "drive"] as const;
const draft = ref<Query>(),
  preview = ref<Result>(),
  busy = ref(false),
  notice = ref(""),
  problem = ref("");
const oauth = computed(() =>
  ["drive", "onedrive"].includes(draft.value?.provider ?? ""),
);
const editing = computed(() => !!draft.value?.provider);
const blocked = computed(
  () =>
    draft.value?.action === "unlink" && preview.value?.items[0]?.tasks.length,
);
const { data, error, isFetching, refetch } = useQuery({
  queryKey: ["remotes", () => props.admin],
  enabled: computed(() => props.admin),
  retry: false,
  gcTime: 0,
  refetchOnWindowFocus: false,
  queryFn: async ({ signal }) => {
    const result = await request<Result>("remotes", {
      ...(await write({ action: "list" })),
      signal,
    });
    if (result.code !== "ok" || !Array.isArray(result.items)) throw new Error();
    return result.items;
  },
});
function failure(e: unknown) {
  return e instanceof ApiError &&
    [
      "remote_conflict",
      "remote_unknown",
      "remote_failed",
      "remote_unavailable",
    ].includes(e.code)
    ? e.code
    : message(e);
}
function close() {
  draft.value = undefined;
  preview.value = undefined;
  problem.value = "";
  busy.value = false;
}
watch(
  () => props.admin,
  () => {
    close();
    notice.value = "";
  },
);
onUnmounted(close);
function open(
  action: Query["action"],
  item?: Item,
  provider: Query["provider"] = "s3",
) {
  const name = draft.value?.name;
  close();
  notice.value = "";
  draft.value = item
    ? {
        action,
        name: item.name,
        version: item.version,
        ...(action === "update"
          ? { provider: item.provider as Query["provider"] }
          : {}),
      }
    : { action, provider, name };
  if (draft.value.provider === "onedrive") draft.value.driveType = "personal";
}
async function submit() {
  const current = draft.value;
  if (!current || busy.value || blocked.value) return;
  const ticket = preview.value?.ticket;
  const q: Query = {
    ...current,
    ...(ticket
      ? { ticket, confirmed: true, allowWake: current.action === "test" }
      : {}),
  };
  busy.value = true;
  problem.value = "";
  try {
    const init = await write(q);
    if (current !== draft.value || !props.admin) return;
    const r = await request<Result>("remotes", init);
    if (current !== draft.value) return;
    if (!ticket) {
      if (
        r.code !== "preview" ||
        !r.ticket ||
        r.items.length !== 1 ||
        r.items[0]?.name !== current.name
      )
        throw new Error();
      preview.value = r;
    } else {
      if (r.code !== "ok") throw new Error();
      notice.value =
        current.action === "test"
          ? "remoteTested"
          : current.action === "unlink"
            ? "remoteRemoved"
            : "remoteSaved";
      close();
      void refetch();
    }
  } catch (e) {
    if (current !== draft.value) return;
    if (ticket) {
      close();
      notice.value =
        e instanceof ApiError &&
        e.status &&
        (e.status < 500 || e.code === "remote_unavailable")
          ? failure(e)
          : "remote_unknown";
      void refetch();
    } else if (
      e instanceof ApiError &&
      (e.status === 403 || e.status === 401)
    ) {
      close();
      notice.value = failure(e);
      void refetch();
    } else
      problem.value =
        e instanceof ApiError && e.status === 400
          ? "remoteInvalid"
          : failure(e);
  } finally {
    if (current === draft.value) busy.value = false;
  }
}
</script>
<template>
  <p v-if="!admin" role="alert">{{ t("adminOnly") }}</p>
  <section v-else>
    <ElButton
      :disabled="isFetching"
      @click="
        notice = '';
        refetch();
      "
      >{{ t("refresh") }}</ElButton
    >
    <ElButton
      type="primary"
      :disabled="!data || !!error || isFetching"
      @click="open('create')"
      >{{ t("remote_create") }}</ElButton
    >
    <p role="status" v-if="notice">{{ t(notice) }}</p>
    <p v-if="isFetching">{{ t("remoteLoading") }}</p>
    <p v-else-if="error" role="alert">{{ t(failure(error)) }}</p>
    <p v-else-if="!data?.length">{{ t("empty") }}</p>
    <table v-else>
      <thead>
        <tr>
          <th>{{ t("remoteName") }}</th>
          <th>{{ t("remoteProvider") }}</th>
          <th>{{ t("remoteTasks") }}</th>
          <th>{{ t("remoteActions") }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="item in data" :key="item.name">
          <td>{{ item.name }}</td>
          <td>{{ t("remote_" + item.provider) }}</td>
          <td>{{ item.tasks.join(", ") || "—" }}</td>
          <td>
            <span v-if="item.external">{{ t("remoteReadOnly") }}</span><template
              v-else
            >
              <ElButton
                v-for="action in ['test', 'update', 'unlink'] as const"
                :key="action"
                @click="open(action, item)"
                >{{ t("remote_" + action) }}</ElButton
              >
            </template>
          </td>
        </tr>
      </tbody>
    </table>
    <ElDialog
      v-if="draft"
      :model-value="true"
      :title="t('remote_' + draft.action)"
      width="560px"
      :show-close="!busy"
      :close-on-click-modal="false"
      :close-on-press-escape="!busy"
      @close="close"
    >
      <template v-if="preview">
        <p>
          {{ draft.name }} · {{ t("remote_" + preview.items[0]!.provider) }}
        </p>
        <p>
          {{ t("remoteTasks") }} ·
          {{ preview.items[0]!.tasks.join(", ") || t("empty") }}
        </p>
        <p>
          {{
            t(
              blocked
                ? "remoteBlocked"
                : draft.action === "test"
                  ? "remoteWake"
                  : draft.action === "unlink"
                    ? "remoteUnlinkHint"
                    : "remoteSaveHint",
            )
          }}
        </p>
      </template>
      <template v-else-if="editing">
        <label
          >{{ t("remoteName")
          }}<ElInput
            v-model="draft.name"
            :disabled="busy || draft.action !== 'create'"
            maxlength="64"
        /></label>
        <label
          >{{ t("remoteProvider")
          }}<ElSelect
            :model-value="draft.provider"
            :disabled="busy || draft.action !== 'create'"
            @change="(p: Query['provider']) => open('create', undefined, p)"
            ><ElOption
              v-for="p in providers"
              :key="p"
              :value="p"
              :label="t('remote_' + p)" /></ElSelect
        ></label>
        <template v-if="oauth">
          <p>{{ t("remoteOAuth", { provider: draft.provider }) }}</p>
          <template v-if="draft.provider === 'onedrive'">
            <label
              >{{ t("remoteDrive")
              }}<ElInput v-model="draft.driveId" :disabled="busy"
            /></label>
            <label
              >{{ t("remoteDriveType")
              }}<ElSelect v-model="draft.driveType" :disabled="busy"
                ><ElOption
                  v-for="v in ['personal', 'business', 'documentLibrary']"
                  :key="v"
                  :value="v"
                  :label="t('remote_' + v)" /></ElSelect
            ></label> </template
        ></template>
        <template v-else>
          <label
            >{{ t(draft.provider === "sftp" ? "remoteHost" : "remoteUrl")
            }}<ElInput v-model="draft.endpoint" :disabled="busy"
          /></label>
          <label v-if="draft.provider === 's3'"
            >{{ t("remoteRegion")
            }}<ElInput v-model="draft.region" :disabled="busy"
          /></label>
          <label
            >{{ t(draft.provider === "s3" ? "remoteKey" : "remoteUser")
            }}<ElInput v-model="draft.user" :disabled="busy" autocomplete="off"
          /></label>
        </template>
        <label
          >{{
            t(
              oauth
                ? "remoteToken"
                : draft.provider === "s3"
                  ? "remoteSecret"
                  : "remotePass",
            )
          }}<ElInput
            v-model="draft.secret"
            type="password"
            autocomplete="new-password"
            :disabled="busy"
        /></label>
      </template>
      <p v-else>{{ draft.name }}</p>
      <p v-if="problem" role="alert">{{ t(problem) }}</p>
      <template #footer>
        <ElButton :disabled="busy" @click="close">{{ t("cancel") }}</ElButton>
        <ElButton
          v-if="!blocked"
          :key="preview ? 'confirm' : 'preview'"
          :loading="busy"
          type="primary"
          :disabled="!draft.name || (editing && !draft.secret)"
          @click="submit"
          >{{ t(preview ? "confirm" : "zvol_preview") }}</ElButton
        >
      </template>
    </ElDialog>
  </section>
</template>
<style scoped>
table {
  width: 100%;
  border-collapse: collapse;
  margin-top: 16px;
}
td,
th {
  text-align: left;
  padding: 12px 6px;
  border-bottom: 1px solid var(--el-border-color);
  overflow-wrap: anywhere;
}
td:last-child {
  white-space: nowrap;
}
label {
  display: block;
  margin-bottom: 10px;
}
</style>
