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
import { protectionMessages } from "../zfs/protectionMessages";
import TransferRuns from "../zfs/TransferRuns.vue";
import ResourceList from "../../components/ResourceList.vue";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/remotes"]["post"];
type Query = Endpoint["requestBody"]["content"]["application/json"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Item = Result["items"][number];
const { t: label } = useI18n({ messages: protectionMessages });
const props = defineProps<{ admin: boolean }>();
const { t } = useI18n();
const providers = ["s3", "webdav", "sftp", "onedrive", "drive"] as const;
const draft = ref<Query>(),
  preview = ref<Result>(),
  busy = ref(false),
  notice = ref(""),
  problem = ref("");
const unit = ref("");
const source = computed(() =>
  draft.value?.direction === "upload"
    ? draft.value.local
    : draft.value?.name + ":" + draft.value?.path,
);
const target = computed(() =>
  draft.value?.direction === "download"
    ? draft.value.local
    : draft.value?.name + ":" + draft.value?.path,
);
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
  networkMode: "always",
  refetchOnReconnect: false,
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
  if (busy.value) return;
  unit.value = "";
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
  if (action === "test") void submit();
  if (action === "transfer")
    Object.assign(draft.value, { mode: "copy", direction: "upload" });
  if (draft.value.provider === "onedrive") draft.value.driveType = "personal";
}
async function submit() {
  const current = draft.value;
  if (!current || busy.value || blocked.value) return;
  const ticket = preview.value?.ticket;
  const q: Query = {
    ...current,
    ...(ticket
      ? {
          ticket,
          confirmed: true,
        }
      : {}),
  };
  busy.value = true;
  problem.value = "";
  try {
    const init = await write(q);
    if (current !== draft.value || !props.admin) return;
    const r = await request<Result>("remotes", init);
    if (current !== draft.value) return;
    if (!ticket && current.action !== "test") {
      if (
        r.code !== "preview" ||
        (current.action === "transfer" && !r.changes) ||
        !r.ticket ||
        r.items.length !== 1 ||
        r.items[0]?.name !== current.name
      )
        throw new Error();
      preview.value = r;
    } else {
      if (r.code !== "ok") throw new Error();
      unit.value = r.unit ?? "";
      notice.value =
        current.action === "transfer"
          ? current.task
            ? "cloudSaved"
            : "cloudSubmitted"
          : current.action === "test"
            ? "remoteTested"
            : current.action === "unlink"
              ? "remoteRemoved"
              : "remoteSaved";
      close();
      if (current.action !== "test") void refetch();
    }
  } catch (e) {
    if (current !== draft.value) return;
    if (current.action === "test") {
      close();
      notice.value = failure(e);
    } else if (ticket) {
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
        current.action === "transfer" &&
        e instanceof ApiError &&
        e.code === "remote_failed"
          ? "cloudFailed"
          : e instanceof ApiError && e.status === 400
            ? "remoteInvalid"
            : failure(e);
  } finally {
    if (current === draft.value) busy.value = false;
  }
}
</script>
<template>
  <p v-if="!admin" role="alert">{{ t("adminOnly") }}</p>
  <section v-else :aria-busy="busy">
    <p v-if="busy && draft?.action === 'test'" role="status">
      {{ t("fetching") }}
    </p>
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
    <p>{{ label("credential") }} {{ t("cloud_sync") }}</p>
    <TransferRuns cloud />
    <p role="status" v-if="notice">{{ t(notice, { unit }) }}</p>
    <p v-if="isFetching">{{ t("remoteLoading") }}</p>
    <p v-else-if="error" role="alert">{{ t(failure(error)) }}</p>
    <p v-else-if="!data?.length">{{ t("empty") }}</p>
    <ResourceList
      v-else
      :rows="data"
      :search-target="(item) => item.name"
      :search-text="(item) => [item.name, ...item.tasks].join(' ')"
      :filters="[
        {
          key: 'provider',
          label: t('remoteProvider'),
          options: [...new Set(data.map((item) => item.provider))].map(
            (value) => ({ value, label: t('remote_' + value) }),
          ),
          matches: (item, v) => item.provider === v,
        },
      ]"
      v-slot="{ rows }"
      ><table class="q-table">
        <thead>
          <tr>
            <th>{{ t("remoteName") }}</th>
            <th>{{ t("remoteProvider") }}</th>
            <th>{{ t("remoteTasks") }}</th>
            <th>{{ t("remoteActions") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="item in rows"
            :data-search-target="item.name"
            :key="item.name"
          >
            <td>{{ item.name }}</td>
            <td>{{ t("remote_" + item.provider) }}</td>
            <td>{{ item.tasks.join(", ") || "—" }}</td>
            <td>
              <template v-if="item.external">
                {{ t("remoteReadOnly") }}
                <ElButton @click="open('transfer', item)">{{
                  t("remote_transfer")
                }}</ElButton> </template
              ><template v-else>
                <ElButton
                  v-for="action in [
                    'test',
                    'transfer',
                    'update',
                    'unlink',
                  ] as const"
                  :key="action"
                  @click="open(action, item)"
                  >{{ t("remote_" + action) }}</ElButton
                >
              </template>
            </td>
          </tr>
        </tbody>
      </table></ResourceList
    >
    <ElDialog
      v-if="draft && draft.action !== 'test'"
      :model-value="true"
      :title="t('remote_' + draft.action)"
      width="680px"
      :show-close="!busy"
      :close-on-click-modal="false"
      :close-on-press-escape="!busy"
      @close="close"
    >
      <template v-if="draft.action === 'transfer'">
        <template v-if="preview?.changes">
          <p>
            {{ t("cloud_" + draft.direction) }} · {{ source }} → {{ target }}
          </p>
          <p>{{ t("cloudCounts", { ...preview.changes }) }}</p>
          <p role="alert">{{ t("cloud_" + draft.mode) }}</p>
          <p v-if="draft.task">
            {{ t("cloudSchedule") }} · {{ draft.task }} · {{ draft.calendar }} ·
            {{ draft.window || t("cloudAnytime") }} · {{ draft.success || "—" }}
          </p>
          <p>{{ t("cloudConfirm") }}</p>
          <label
            >{{ t("cloudTarget", { target })
            }}<ElInput
              v-model="draft.confirmTarget"
              :disabled="busy"
              autocomplete="off"
          /></label>
          <label
            >{{ t("cloudPassword")
            }}<ElInput
              v-model="draft.password"
              :disabled="busy"
              type="password"
              autocomplete="current-password"
          /></label>
        </template>
        <template v-else>
          <p v-if="data?.find((item) => item.name === draft?.name)?.external">
            {{ t("cloudExternal") }}
          </p>
          <label
            >{{ t("cloudDirection")
            }}<ElSelect v-model="draft.direction" :disabled="busy"
              ><ElOption
                v-for="v in ['upload', 'download']"
                :key="v"
                :value="v"
                :label="t('cloud_' + v)" /></ElSelect
          ></label>
          <label
            >{{ t("cloudMode")
            }}<ElSelect v-model="draft.mode" :disabled="busy"
              ><ElOption
                v-for="v in ['copy', 'sync']"
                :key="v"
                :value="v"
                :label="t('cloud_' + v)" /></ElSelect
          ></label>
          <p>{{ t("cloud_" + draft.mode) }}</p>
          <p v-if="draft.direction === 'download' && draft.mode === 'sync'">
            {{ t("cloudSourceId") }}
          </p>
          <label
            v-for="field in [
              'local',
              'path',
              'task',
              'calendar',
              'window',
              'success',
            ] as const"
            :key="field"
            >{{ t("cloud_" + field, { name: draft.name })
            }}<ElInput v-model="draft[field]" :disabled="busy"
          /></label>
        </template>
      </template>
      <template v-else-if="preview">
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
          :disabled="
            !draft.name ||
            (editing && !draft.secret) ||
            (draft.action === 'transfer' &&
              (!draft.local ||
                !draft.path ||
                !!draft.task !== !!draft.calendar ||
                (!!preview &&
                  (!draft.password || draft.confirmTarget !== target))))
          "
          @click="submit"
          >{{ t(preview ? "confirm" : "zvol_preview") }}</ElButton
        >
      </template>
    </ElDialog>
  </section>
</template>
<style scoped>
p {
  overflow-wrap: anywhere;
}
td:last-child .el-button {
  margin: 4px;
}
label {
  display: block;
  margin-bottom: 10px;
}
</style>
