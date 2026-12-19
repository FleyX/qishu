<script setup lang="ts">
import EditSurface from "../../components/EditSurface.vue";
import DualAccess from "./DualAccess.vue";
import { computed, ref, watch } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { useI18n } from "vue-i18n";
import { ElButton, ElDialog, ElInput } from "element-plus";
import "element-plus/theme-chalk/el-dialog.css";
import "element-plus/theme-chalk/el-input.css";
import { ApiError, request } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
import ManagedShares from "./ManagedShares.vue";
import Directories from "./Directories.vue";
import ShareHistory from "./ShareHistory.vue";
import { messages } from "./messages";
type Post = paths["/api/shares"]["post"];
type Result = Post["responses"][200]["content"]["application/json"]["data"];
type Query = Post["requestBody"]["content"]["application/json"];
const props = defineProps<{ admin: boolean; observation?: boolean }>();
const { t } = useI18n({ messages });
const { t: common } = useI18n({ useScope: "global" });
const directoryOpen = ref(false);
const directory = ref<InstanceType<typeof Directories>>();
const denial = ref("");
const protocols = ["smb", "nfs"] as const;
type Protocol = (typeof protocols)[number];
const pathsByProtocol = {
  smb: "/etc/samba/smb.conf",
  nfs: "/etc/exports.d/qishu.exports",
};
const packages = {
  smb: "apt install samba smbclient",
  nfs: "apt install nfs-kernel-server",
};
const selected = ref<Protocol>(),
  target = ref(""),
  password = ref(""),
  notice = ref(""),
  busy = ref(false);
const { data, error, isFetching, refetch } = useQuery({
  queryKey: ["shareSetup", () => props.admin, () => props.observation],
  enabled: computed(() => props.admin),
  gcTime: 0,
  retry: false,
  refetchOnReconnect: false,
  refetchOnWindowFocus: false,
  queryFn: async ({ signal }) => {
    const r = await request<Result>("shares", {
      ...(await write({ action: props.observation ? "list" : "preview" })),
      signal,
    });
    if (
      r.code !== (props.observation ? "ok" : "preview") ||
      !r.smb ||
      !r.nfs ||
      !r.references
    )
      throw new Error();
    return r;
  },
});
const rows = computed(() =>
  protocols.map((key) => ({ key, status: data.value?.[key] })),
);
const refs = computed(() => data.value?.references);
function clear() {
  selected.value = undefined;
  target.value = "";
  password.value = "";
}
watch(
  () => [props.admin, props.observation, error.value],
  () => {
    if (
      !props.admin ||
      props.observation ||
      ["unauthorized", "forbidden"].includes(message(error.value))
    )
      directoryOpen.value = false;
  },
);
watch(
  () => props.admin,
  () => {
    clear();
    notice.value = "";
  },
);
function failure(e: unknown) {
  return e instanceof ApiError && e.status === 503
    ? common("editor_unavailable")
    : common(message(e));
}
async function apply() {
  const action = selected.value;
  if (
    !props.admin ||
    busy.value ||
    isFetching.value ||
    error.value ||
    !action ||
    !data.value?.ticket ||
    target.value !== pathsByProtocol[action] ||
    !password.value
  )
    return;
  busy.value = true;
  const q: Query = {
    action,
    confirmed: true,
    confirmTarget: target.value,
    password: password.value,
    ticket: data.value.ticket,
  };
  clear();
  try {
    const r = await request<Result>("shares", await write(q));
    notice.value = "result_" + r.code;
  } catch (e) {
    notice.value =
      e instanceof ApiError && e.status >= 400 && e.status < 500
        ? message(e)
        : "result_unknown";
  } finally {
    if (props.admin) await refetch();
    busy.value = false;
  }
}
</script>
<template>
  <p v-if="!admin" role="alert">{{ common("adminOnly") }}</p>
  <section v-else class="share-setup">
    <div class="heading">
      <h1>{{ common("shares") }}</h1>
      <ElButton :disabled="busy || isFetching" @click="refetch()">{{
        t("refreshPreview")
      }}</ElButton>
      <ElButton
        v-if="
          !observation &&
          !denial &&
          !['unauthorized', 'forbidden'].includes(message(error))
        "
        @click="directoryOpen = true"
        >{{ common("directoryRequest") }}</ElButton
      >
    </div>
    <p v-if="denial" role="alert">{{ common(denial) }}</p>
    <p v-if="notice" role="status">
      {{ notice.startsWith("result_") ? t(notice) : common(notice) }}
    </p>
    <p v-if="isFetching || busy" role="status">{{ t("reading") }}</p>
    <p v-else-if="error" role="alert">{{ failure(error) }}</p>
    <ManagedShares
      v-if="!observation && data && !error"
      :disabled="busy || isFetching"
      :data="data"
      @refresh="refetch()"
      @complete="
        notice = $event;
        refetch();
      "
    />
    <template v-if="data && !error && !busy && !isFetching">
      <p>{{ t("intro") }}</p>
      <div class="protocols q-grid">
        <section class="q-panel" v-for="{ key, status } in rows" :key="key">
          <template v-if="status">
            <h2>{{ key.toUpperCase() }}</h2>
            <p>
              {{ t("config") }} · <strong>{{ t(status.state) }}</strong>
            </p>
            <p>{{ t("service") }} · {{ t(status.service) }}</p>
            <p>
              {{ t("external") }} ·
              {{
                status.entries.join(", ") ||
                (["ready", "managed"].includes(status.state)
                  ? t("none")
                  : common("unknown"))
              }}
            </p>
            <p v-if="status.missing.length">
              {{ status.missing.join(", ") }}<br />{{ t("install")
              }}<br /><code>{{ packages[key] }}</code>
            </p>
            <p>
              {{ t(status.state === "managed" ? "managedPlan" : key + "Plan") }}
            </p>
            <ElButton
              v-if="
                !observation &&
                status.state === 'ready' &&
                status.service === 'active' &&
                data.ticket
              "
              type="primary"
              @click="selected = key"
              >{{ t("start", { protocol: key.toUpperCase() }) }}</ElButton
            >
          </template>
        </section>
      </div>
      <p>{{ t("migration") }}</p>
      <DualAccess :data="data" />
      <section v-if="refs">
        <h3>{{ t("knownRefs") }}</h3>
        <p v-if="!refs.complete">{{ t("incomplete") }}</p>
        <p v-if="refs.users.length || refs.uids.length">
          {{ t("usersLabel") }} ·
          {{
            [...refs.users, ...refs.uids.map((id) => "UID " + id)].join(", ")
          }}
        </p>
        <p v-if="refs.groups.length || refs.gids.length">
          {{ t("groupsLabel") }} ·
          {{
            [...refs.groups, ...refs.gids.map((id) => "GID " + id)].join(", ")
          }}
        </p>
        <p
          v-if="
            refs.complete &&
            !refs.users.length &&
            !refs.groups.length &&
            !refs.uids.length &&
            !refs.gids.length
          "
        >
          {{ t("noRefs") }}
        </p>
      </section>
    </template>
    <ElDialog
      :model-value="!!selected"
      width="540px"
      :title="t('start', { protocol: selected?.toUpperCase() })"
      @close="clear"
    >
      <form v-if="selected" @submit.prevent="apply">
        <p>{{ t(selected + "Plan") }}</p>
        <p>{{ t("instruction", { path: pathsByProtocol[selected] }) }}</p>
        <ElInput
          v-model="target"
          :aria-label="common('target')"
          autocomplete="off"
        />
        <ElInput
          v-model="password"
          :aria-label="common('password')"
          :placeholder="common('password')"
          type="password"
          autocomplete="current-password"
        />
        <ElButton @click="clear">{{ common("cancel") }}</ElButton>
        <ElButton
          native-type="submit"
          type="primary"
          :disabled="target !== pathsByProtocol[selected] || !password"
          >{{ t("apply") }}</ElButton
        >
      </form>
    </ElDialog>
    <ShareHistory
      class="q-panel"
      v-if="!observation && data && !error"
      :disabled="busy || isFetching"
      @refresh="refetch()"
    />
    <EditSurface
      drawer
      v-if="directoryOpen && !observation"
      :title="common('directoryRequest')"
      :busy="directory?.busy"
      @cancel="directoryOpen = false"
    >
      <Directories
        ref="directory"
        :admin="admin"
        @changed="refetch()"
        @denied="
          denial = $event;
          directoryOpen = false;
        "
      />
      <ElButton :disabled="directory?.busy" @click="directoryOpen = false">{{
        common("dsClose")
      }}</ElButton></EditSurface
    >
  </section>
</template>
<style scoped>
.heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
}
h1 {
  font-size: 23px;
  margin: 0;
}
.share-setup {
  overflow-wrap: anywhere;
  line-height: 1.55;
}
.share-setup > .directory {
  margin-top: var(--q-gap);
}
.protocols {
  margin-block: var(--q-gap);
}
.el-input {
  margin-bottom: 16px;
}
</style>
