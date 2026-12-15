<script setup lang="ts">
import DualAccess from "./DualAccess.vue";
import { computed, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { ElButton, ElInput, ElCheckbox, ElDialog } from "element-plus";
import "element-plus/theme-chalk/el-checkbox.css";
import { ApiError, request } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
import { messages } from "./exports";
type Post = paths["/api/shares"]["post"];
type Result = Post["responses"][200]["content"]["application/json"]["data"];
type Query = Post["requestBody"]["content"]["application/json"];
type Item = NonNullable<Result["exports"]>[number];
type Action = "exportCreate" | "exportUpdate" | "exportDelete";
const props = defineProps<{ data: Result; disabled: boolean }>();
const emit = defineEmits<{ refresh: [] }>();
const { t, te } = useI18n({ messages });
const { t: common } = useI18n({ useScope: "global" });
const fresh = () => ({
  address: "",
  writable: false,
  async: false,
  noRootSquash: false,
});
const action = ref<Action>(),
  draft = ref<Item>({ path: "", clients: [] }),
  preview = ref<Result>(),
  ticket = computed(() => preview.value?.ticket),
  password = ref(""),
  target = ref(""),
  busy = ref(false),
  notice = ref(""),
  checks = ref<Result["checks"]>([]);
function clear() {
  preview.value = undefined;
  action.value = undefined;
  password.value = target.value = "";
}
watch(() => props.data.exportRevision, clear);
function start(a: Action, item?: Item) {
  clear();
  notice.value = "";
  checks.value = [];
  action.value = a;
  draft.value = item
    ? { path: item.path, clients: item.clients.map((c) => ({ ...c })) }
    : { path: "", clients: [fresh()] };
}
async function submit() {
  const version = props.data.exportRevision;
  const confirmed = !!ticket.value;
  if (
    !action.value ||
    !version ||
    busy.value ||
    props.disabled ||
    (confirmed && (!password.value || target.value !== draft.value.path))
  )
    return;
  const q: Query = {
    action: action.value,
    export: {
      ...draft.value,
      version,
      clients: action.value === "exportDelete" ? [] : draft.value.clients,
    },
  };
  if (confirmed)
    Object.assign(q, {
      confirmed,
      ticket: ticket.value,
      password: password.value,
      confirmTarget: target.value,
    });
  password.value = "";
  busy.value = true;
  notice.value = "";
  try {
    const r = await request<Result>("shares", await write(q));
    if (!confirmed && r.code === "preview" && r.ticket) {
      preview.value = r;
      return;
    }
    notice.value = r.code === "preview" ? "unknown" : r.code;
    checks.value = r.checks;
  } catch (e) {
    notice.value =
      e instanceof ApiError && e.status >= 400 && e.status < 500
        ? message(e)
        : confirmed
          ? "unknown"
          : "unavailable";
  } finally {
    busy.value = false;
    if (confirmed) {
      clear();
      emit("refresh");
    }
  }
}
</script>
<template>
  <section v-if="data.nfs?.state === 'managed' || notice" class="exports">
    <h2>{{ t("title") }}</h2>
    <p>{{ t("scope") }}</p>
    <p v-if="notice && !action" role="alert">
      {{ te(notice) ? t(notice) : common(notice) }}
    </p>
    <ul v-if="checks?.length">
      <li v-for="c in checks" :key="c.address">
        {{ c.address }} · {{ t("check_" + c.state) }}
      </li>
    </ul>
    <template v-if="data.exportRevision">
      <p v-if="!data.exports?.length">{{ t("empty") }}</p>
      <section
        v-for="item in data.exports"
        :data-search-target="item.path"
        :key="item.path"
      >
        <strong>{{ item.path }}</strong>
        <ElButton
          :disabled="disabled || busy"
          @click="start('exportUpdate', item)"
          >{{ t("exportUpdate") }}</ElButton
        >
        <ElButton
          :disabled="disabled || busy"
          @click="start('exportDelete', item)"
          >{{ t("exportDelete") }}</ElButton
        >
        <ul>
          <li v-for="c in item.clients" :key="c.address">
            {{ c.address }} · {{ c.writable ? "rw" : "ro" }} ·
            {{ c.async ? "async" : "sync" }} ·
            {{ c.noRootSquash ? "no_root_squash" : "root_squash" }}
          </li>
        </ul>
      </section>
      <ElButton :disabled="disabled || busy" @click="start('exportCreate')">{{
        t("exportCreate")
      }}</ElButton>
    </template>
    <p v-else>{{ t("blocked") }}</p>
    <ElDialog
      :model-value="!!action"
      :title="action ? t(action) : ''"
      width="760px"
      :show-close="!busy"
      :close-on-press-escape="!busy"
      :close-on-click-modal="false"
      @close="clear"
    >
      <form v-if="action" @submit.prevent="submit">
        <p v-if="notice" role="alert">
          {{ te(notice) ? t(notice) : common(notice) }}
        </p>
        <p>{{ t(action === "exportDelete" ? "keep" : "format") }}</p>
        <ElInput
          v-model="draft.path"
          :aria-label="t('path')"
          :placeholder="t('path')"
          :disabled="action !== 'exportCreate' || !!ticket || busy"
        />
        <fieldset :disabled="!!ticket || busy || action === 'exportDelete'">
          <legend>{{ t("clients") }}</legend>
          <div v-for="(c, i) in draft.clients" :key="i">
            <div class="client">
              <ElInput
                v-model.trim="c.address"
                :aria-label="t('address', { n: i + 1 })"
                :placeholder="t('address', { n: i + 1 })"
              />
              <ElCheckbox v-model="c.writable">{{ t("write") }}</ElCheckbox>
              <ElCheckbox v-model="c.async">async</ElCheckbox>
              <ElCheckbox v-model="c.noRootSquash">no_root_squash</ElCheckbox>
              <ElButton
                :disabled="draft.clients.length === 1"
                @click="draft.clients.splice(i, 1)"
                >{{ t("remove") }}</ElButton
              >
            </div>
            <p v-if="c.async">{{ t("asyncRisk") }}</p>
            <p v-if="c.noRootSquash">{{ t("rootRisk") }}</p>
          </div>
          <ElButton
            v-if="!ticket && action !== 'exportDelete'"
            :disabled="draft.clients.length >= 32"
            @click="draft.clients.push(fresh())"
            >{{ t("add") }}</ElButton
          >
        </fieldset>
        <template v-if="ticket">
          <DualAccess
            v-if="preview"
            :data="preview"
            :path="draft.path"
            peer="smb"
          />
          <p>{{ t("confirm", { path: draft.path }) }}</p>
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
        </template>
        <ElButton :disabled="busy" @click="clear">{{
          common("cancel")
        }}</ElButton>
        <ElButton
          type="primary"
          native-type="submit"
          :loading="busy"
          :disabled="
            disabled ||
            !draft.path ||
            draft.clients.some((c) => !c.address) ||
            (!!ticket && (!password || target !== draft.path))
          "
          >{{ t(ticket ? "apply" : "preview") }}</ElButton
        >
      </form>
    </ElDialog>
  </section>
</template>
<style scoped>
.exports {
  border-top: 1px solid var(--el-border-color);
  margin-block: 18px;
}
strong {
  margin-right: 18px;
}
.client {
  display: grid;
  grid-template-columns: 1fr repeat(4, auto);
  align-items: center;
  gap: 10px;
  margin-block: 8px;
}
.el-checkbox {
  margin: 0;
}
fieldset {
  border: 1px solid var(--el-border-color);
  margin: 14px 0;
  max-height: 32vh;
  overflow: auto;
}
form {
  max-height: 65vh;
  overflow: auto;
  padding: 4px;
}
form > .el-input {
  margin-bottom: 10px;
}
</style>
