<script setup lang="ts">
import { ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { ElButton, ElInput, ElDialog } from "element-plus";
import type { paths } from "../../openapi";
import { ApiError, request } from "../../api";
import { message, write } from "../auth/session";
import { messages } from "./history";
type Post = paths["/api/shares"]["post"];
type Result = Post["responses"][200]["content"]["application/json"]["data"];
type Query = Post["requestBody"]["content"]["application/json"];
const props = defineProps<{ disabled: boolean }>();
const emit = defineEmits<{ refresh: [] }>();
const { t, locale, te } = useI18n({ messages });
const { t: common } = useI18n({ useScope: "global" });
const protocols = ["smb", "nfs"] as const;
type Protocol = (typeof protocols)[number];
const selected = ref<Protocol>("smb"),
  versions = ref<Result["versions"]>(),
  diff = ref<Result>(),
  result = ref<Result>(),
  busy = ref(false),
  notice = ref(""),
  version = ref(""),
  target = ref(""),
  password = ref("");
function clear() {
  diff.value = undefined;
  version.value = target.value = password.value = "";
}
watch(
  () => props.disabled,
  (v) => {
    if (v) {
      clear();
      versions.value = undefined;
    }
  },
);
async function run(protocol: Protocol, id = "", confirm = false) {
  if (props.disabled || busy.value) return;
  const q: Query = id
    ? { action: `${protocol}Restore`, version: id }
    : { action: `${protocol}History` };
  if (confirm) {
    if (
      !id ||
      version.value !== id ||
      !diff.value?.ticket ||
      !password.value ||
      target.value !== id
    )
      return;
    Object.assign(q, {
      ticket: diff.value.ticket,
      confirmed: true,
      password: password.value,
      confirmTarget: id,
    });
  }
  clear();
  busy.value = true;
  selected.value = protocol;
  result.value = undefined;
  notice.value = "";
  if (!id || confirm) versions.value = undefined;
  try {
    const r = await request<Result>("shares", await write(q));
    if (!confirm && r.code === "preview") {
      if (props.disabled) return;
      if (!id) versions.value = r.versions ?? [];
      else if (r.ticket) {
        diff.value = r;
        version.value = id;
      } else notice.value = "same";
    } else {
      notice.value = r.code === "preview" ? "unknown" : r.code;
      result.value = r;
    }
  } catch (e) {
    versions.value = undefined;
    notice.value =
      e instanceof ApiError && e.status >= 400 && e.status < 500
        ? message(e)
        : confirm
          ? "unknown"
          : "unavailable";
  } finally {
    busy.value = false;
    if (confirm) emit("refresh");
  }
}
</script>
<template>
  <section class="history">
    <h2>{{ t("title") }}</h2>
    <p>{{ t("scope") }}</p>
    <ElButton
      v-for="p in protocols"
      :key="p"
      :disabled="disabled || busy"
      @click="run(p)"
      >{{ t("read", { protocol: p.toUpperCase() }) }}</ElButton
    >
    <p v-if="busy" role="status">{{ t("loading") }}</p>
    <p v-if="notice" role="status">
      {{ selected.toUpperCase() }} ·
      {{ te(notice) ? t(notice) : common(notice) }}
    </p>
    <template v-if="notice === 'unknown'">
      <p role="alert">{{ t(selected + "Manual") }}</p>
      <p v-if="selected === 'smb'">
        {{ t("file") }} · {{ t(result?.configState ?? "unchecked") }}
      </p>
      <p v-for="item in result?.checks" :key="item.path + ':' + item.address">
        {{ item.path }} · {{ item.address }} ·
        {{ t(item.state === "unknown" ? "unchecked" : item.state) }}
      </p>
    </template>
    <template v-if="versions">
      <h3>{{ selected.toUpperCase() }}</h3>
      <p v-if="!versions.length">{{ t("empty") }}</p>
      <table v-else>
        <thead>
          <tr>
            <th>{{ t("version") }}</th>
            <th>{{ t("archived") }}</th>
            <th>{{ t("compare") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="v in versions" :key="v.id">
            <td>{{ v.id }}</td>
            <td>{{ new Date(v.at).toLocaleString(locale) }}</td>
            <td>
              <ElButton
                :disabled="disabled || busy"
                @click="run(selected, v.id)"
                >{{ t("compare") }} · {{ v.id }}</ElButton
              >
            </td>
          </tr>
        </tbody>
      </table>
    </template>
    <ElDialog
      :model-value="!!diff"
      width="860px"
      top="5vh"
      :title="selected.toUpperCase() + ' · ' + t('compare')"
      @close="clear"
    >
      <form v-if="diff" @submit.prevent="run(selected, version, true)">
        <div class="changes" tabindex="0">
          <div v-for="key in ['before', 'after'] as const" :key="key">
            <strong>{{ t(key) }}</strong>
            <pre>{{ diff[key] || t("none") }}</pre>
          </div>
        </div>
        <p>{{ t(selected) }}</p>
        <p>{{ t("confirm", { id: version }) }}</p>
        <ElInput
          v-model="target"
          :aria-label="t('version')"
          :placeholder="t('version')"
          autocomplete="off"
        />
        <ElInput
          v-model="password"
          type="password"
          autocomplete="current-password"
          :aria-label="common('password')"
          :placeholder="common('password')"
        />
        <ElButton @click="clear">{{ common("cancel") }}</ElButton>
        <ElButton
          native-type="submit"
          type="primary"
          :disabled="target !== version || !password || disabled || busy"
          >{{ t("submit") }}</ElButton
        >
      </form>
    </ElDialog>
  </section>
</template>
<style scoped>
table {
  width: 100%;
  text-align: left;
  border-collapse: collapse;
}
td,
th {
  border-bottom: 1px solid var(--el-border-color);
  padding: 6px;
}
.changes {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px;
  max-height: 35vh;
  overflow: auto;
  background: var(--el-fill-color-light);
  padding: 12px;
}
pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.el-input {
  margin-bottom: 12px;
}
</style>
