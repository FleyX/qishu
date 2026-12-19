<script setup lang="ts">
import NavigationList from "./NavigationList.vue";
import { ref, onUnmounted } from "vue";
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useI18n } from "vue-i18n";
import {
  ElButton,
  ElDialog,
  ElInput,
  ElInputNumber,
  ElIcon,
} from "element-plus";
import {
  Grid,
  Monitor,
  Folder,
  Document,
  Star,
  StarFilled,
} from "@element-plus/icons-vue";
import "element-plus/theme-chalk/el-dialog.css";
import "element-plus/theme-chalk/el-overlay.css";
import "element-plus/theme-chalk/el-input.css";
import "element-plus/theme-chalk/el-input-number.css";
import { request, ApiError } from "../../api";
import { message, write } from "../auth/session";
import type { paths } from "../../openapi";
type API = paths["/api/navigation"];
type Data = API["get"]["responses"][200]["content"]["application/json"]["data"];
type Change = API["post"]["requestBody"]["content"]["application/json"];
type Entry = Data["links"][number];
const props = defineProps<{ admin?: boolean; favorites?: boolean }>();
const { t } = useI18n();
const client = useQueryClient();
const icons = {
  grid: Grid,
  monitor: Monitor,
  folder: Folder,
  document: Document,
};
const modes = ["internal", "external"] as const;
const busy = ref(false),
  notice = ref(""),
  editing = ref(false),
  id = ref("");
const blank: Entry["link"] = {
  name: "",
  description: "",
  group: "",
  position: 0,
  icon: "grid",
  internal: "",
  external: "",
};
const draft = ref({ ...blank });
let active = true;
onUnmounted(() => {
  active = false;
});
function failure(e: unknown) {
  if (active && e instanceof ApiError && e.status === 401)
    client.setQueryData(["session"], null);
  return message(e) === "not_found" ? "navGone" : message(e);
}
const { data, error, isPending, refetch } = useQuery({
  queryKey: ["navigation", client.getQueryData(["session"])],
  retry: false,
  gcTime: 0,
  networkMode: "always",
  queryFn: async ({ signal }) => {
    try {
      const value = await request<Data>("navigation", { signal });
      if (
        !modes.includes(value.mode) ||
        !Array.isArray(value.links) ||
        value.links.some(
          (x) =>
            !x.id ||
            typeof x.favorite !== "boolean" ||
            !Object.hasOwn(icons, x.link.icon) ||
            typeof x.link.name !== "string" ||
            modes.some((mode) => typeof x.link[mode] !== "string"),
        )
      )
        throw new Error();
      return value;
    } catch (e) {
      if (!signal.aborted) failure(e);
      throw e;
    }
  },
});
function groups(rows: Entry[]) {
  const result = new Map<string, Entry[]>();
  for (const x of rows) {
    const group = x.link.group;
    if (!result.has(group)) result.set(group, []);
    result.get(group)!.push(x);
  }
  return result;
}
function edit(x?: Entry) {
  notice.value = "";
  id.value = x?.id ?? "";
  draft.value = { ...(x?.link ?? blank) };
  editing.value = true;
}
async function save(body: Change) {
  if (busy.value) return;
  busy.value = true;
  notice.value = "";
  try {
    const init = await write(body);
    if (!active) return;
    const result = await request<
      API["post"]["responses"][200]["content"]["application/json"]["data"]
    >("navigation", init);
    if (result.status !== "ok") throw new Error();
    editing.value = false;
    notice.value = "success";
    if (active) await refetch();
  } catch (e) {
    notice.value = failure(e);
    if (e instanceof ApiError && [403, 404].includes(e.status)) {
      editing.value = false;
      if (active) await refetch();
    }
  } finally {
    busy.value = false;
  }
}
function remove(x: Entry) {
  if (window.confirm(t("navConfirm", { name: x.link.name })))
    void save({ action: "delete", id: x.id, confirmed: true });
}
async function openLink(x: Entry) {
  if (busy.value) return;
  busy.value = true;
  notice.value = "";
  try {
    // 旧页面可能仍显示已删除的收藏，跳转前重新读取本人偏好和公共链接。
    const shown = data.value?.mode;
    const latest = await refetch();
    if (!active || latest.error || !latest.data) return;
    const current = latest.data.links.find((item) => item.id === x.id);
    if (!current || (props.favorites && !current.favorite)) {
      notice.value = "navGone";
      return;
    }
    const address = current.link[latest.data.mode];
    if (!address) {
      notice.value = "navMissing";
      return;
    }
    if (shown !== latest.data.mode || address !== x.link[shown]) {
      notice.value = "navGone";
      return;
    }
    const url = new URL(address);
    if (
      !["http:", "https:"].includes(url.protocol) ||
      url.username ||
      url.password
    )
      throw new Error();
    const anchor = document.createElement("a");
    anchor.href = url.href;
    anchor.rel = "noreferrer";
    anchor.click();
  } catch {
    notice.value = "navInvalid";
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <section :class="{ favorites }">
    <div class="bar">
      <h2 v-if="favorites">{{ t("favorites") }}</h2>
      <h1 v-else>{{ t("navigation") }}</h1>
      <ElButton
        :disabled="busy"
        @click="
          notice = '';
          refetch();
        "
        >{{ t("refresh") }}</ElButton
      >
      <template v-if="data && !error">
        <ElButton
          v-for="mode in modes"
          :key="mode"
          :aria-pressed="data.mode === mode"
          :type="data.mode === mode ? 'primary' : 'default'"
          :disabled="busy"
          @click="save({ action: 'mode', mode })"
          >{{
            t(mode === "internal" ? "navInternal" : "navExternal")
          }}</ElButton
        >
        <ElButton
          type="primary"
          v-if="admin"
          :disabled="busy"
          @click="edit()"
          >{{ t("navAdd") }}</ElButton
        >
      </template>
    </div>
    <p v-if="isPending" role="status">{{ t("fetching") }}</p>
    <p v-else-if="error" role="alert">{{ t(message(error)) }}</p>
    <template v-else-if="data">
      <p
        v-if="notice && !editing"
        :role="notice === 'success' ? 'status' : 'alert'"
      >
        {{ t(notice) }}
      </p>
      <NavigationList
        :links="data.links"
        :favorites="favorites"
        v-slot="{ rows }"
      >
        <div
          v-for="[group, items] in groups(rows)"
          :key="group"
          :class="{ 'q-panel': !favorites }"
        >
          <h3>{{ group || t("navOther") }}</h3>
          <div
            v-for="item in items"
            :data-search-target="item.id"
            :key="item.id"
            class="row"
          >
            <ElIcon :size="20"
              ><component :is="icons[item.link.icon]"
            /></ElIcon>
            <div class="detail">
              <strong>{{ item.link.name }}</strong>
              <div>{{ item.link.description }}</div>
            </div>
            <ElButton
              v-if="item.link[data.mode]"
              link
              type="primary"
              :disabled="busy"
              @click="openLink(item)"
              >{{ item.link[data.mode] }}</ElButton
            >
            <span v-else>{{ t("navMissing") }}</span>
            <ElButton
              :disabled="busy"
              :icon="item.favorite ? StarFilled : Star"
              @click="
                save({
                  action: item.favorite ? 'unfavorite' : 'favorite',
                  id: item.id,
                })
              "
              >{{
                t(item.favorite ? "navUnfavorite" : "navFavorite")
              }}</ElButton
            >
            <template v-if="admin">
              <ElButton :disabled="busy" @click="edit(item)">{{
                t("navEdit")
              }}</ElButton>
              <ElButton :disabled="busy" @click="remove(item)">{{
                t("navDelete")
              }}</ElButton>
            </template>
          </div>
        </div>
      </NavigationList>
    </template>
    <ElDialog
      v-if="admin && !error"
      v-model="editing"
      width="520px"
      :title="t(id ? 'navEdit' : 'navAdd')"
    >
      <form
        @submit.prevent="
          save({ action: id ? 'update' : 'create', id, link: draft })
        "
      >
        <label
          >{{ t("navName")
          }}<ElInput v-model="draft.name" required maxlength="64"
        /></label>
        <label
          >{{ t("navDescription")
          }}<ElInput v-model="draft.description" maxlength="200"
        /></label>
        <label
          >{{ t("navGroup") }}<ElInput v-model="draft.group" maxlength="64"
        /></label>
        <label
          >{{ t("navPosition") }}
          <ElInputNumber
            v-model="draft.position"
            :min="0"
            :max="9999"
            :precision="0"
        /></label>
        <div>
          {{ t("navIcon") }}
          <ElButton
            v-for="(icon, key) in icons"
            :key="key"
            :icon="icon"
            :aria-pressed="draft.icon === key"
            :type="draft.icon === key ? 'primary' : 'default'"
            :title="t('nav' + key[0].toUpperCase() + key.slice(1))"
            :aria-label="t('nav' + key[0].toUpperCase() + key.slice(1))"
            @click="draft.icon = key"
          />
        </div>
        <label
          >{{ t("navInternal")
          }}<ElInput v-model="draft.internal" type="url" maxlength="1024"
        /></label>
        <label
          >{{ t("navExternal")
          }}<ElInput v-model="draft.external" type="url" maxlength="1024"
        /></label>
        <p>{{ t("navInvalid") }}</p>
        <p v-if="notice" role="alert">{{ t(notice) }}</p>
        <div>
          <ElButton @click="editing = false">{{
            t("cancel")
          }}</ElButton><ElButton
            native-type="submit"
            type="primary"
            :loading="busy"
            >{{ t("navSave") }}</ElButton
          >
        </div>
      </form>
    </ElDialog>
  </section>
</template>
<style scoped>
.bar,
.row {
  display: flex;
  align-items: center;
  gap: 10px;
}
h2,
.detail {
  margin-right: auto;
}
section,
.detail {
  overflow-wrap: anywhere;
}
.row {
  padding: 12px;
  border-bottom: 1px solid var(--el-border-color);
  background: var(--el-bg-color);
}
.row .is-link {
  max-width: 35%;
  white-space: normal;
  word-break: break-all;
  height: auto;
}
form {
  display: grid;
  gap: 10px;
}
form p {
  margin: 0;
}

.bar,
.row {
  flex-wrap: wrap;
}
h1 {
  font-size: 23px;
  margin: 0 auto 0 0;
}
h2 {
  font-size: 14px;
  margin: 0 auto 0 0;
}
h3 {
  font-size: 14px;
  margin-top: 0;
}
.bar {
  margin-bottom: var(--q-gap);
}
.bar .el-button + .el-button,
.row .el-button + .el-button {
  margin-left: 0;
}
.favorites h3 {
  margin: 8px 0;
  color: var(--el-text-color-regular);
  font-size: 12px;
}
.favorites .row {
  padding: 6px 0;
}
.favorites .row .is-link {
  max-width: 100%;
}
.detail {
  flex: 1 1 120px;
}
.row:last-child {
  border-bottom: 0;
}
.row:hover {
  background: var(--q-soft);
}
.detail div {
  color: var(--el-text-color-regular);
}
</style>
