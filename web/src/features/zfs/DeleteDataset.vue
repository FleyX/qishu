<script setup lang="ts">
import { ref } from "vue";
import { ElDialog, ElButton, ElInput, ElCheckbox } from "element-plus";
import "element-plus/theme-chalk/el-input.css";
import "element-plus/theme-chalk/el-dialog.css";
import "element-plus/theme-chalk/el-checkbox.css";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import { message, write } from "../auth/session";
import type { paths } from "../../openapi";
type Route = paths["/api/zfs/delete"]["post"];
type Body = Route["requestBody"]["content"]["application/json"];
type Report = Route["responses"][200]["content"]["application/json"]["data"];
const { t } = useI18n();
const emit = defineEmits<{ refresh: [] }>();
const name = ref(""),
  confirmName = ref(""),
  password = ref(""),
  failure = ref("");
const recursive = ref(false),
  confirmed = ref(false),
  busy = ref(false),
  visible = ref(false);
const report = ref<Report>();
const differences = ref<string[]>([]);
const key = "zfs.delete.review";
function restore() {
  try {
    const value = sessionStorage.getItem(key);
    // 旧版本的明文清单不具备可核对的来源。
    if (value && /^[A-Za-z0-9_-]+$/.test(value)) return value;
    sessionStorage.removeItem(key);
  } catch {
    return;
  }
}
const pending = ref(restore());
const unresolved = ref<string[]>([]);
function forget() {
  pending.value = undefined;
  unresolved.value = [];
  try {
    sessionStorage.removeItem(key);
  } catch {
    return;
  }
}
function reset() {
  confirmName.value = password.value = failure.value = "";
  confirmed.value = false;
  report.value = undefined;
  differences.value = [];
}
function open(target: string) {
  reset();
  name.value = target;
  recursive.value = false;
  visible.value = true;
}
defineExpose({ open });
async function run(action: "preview" | "confirm" | "review") {
  if (busy.value) return;
  const change = action === "confirm";
  const before = report.value?.items ?? [];
  let body: Body = { name: name.value, recursive: recursive.value };
  if (action === "review") {
    const prior = pending.value;
    if (!prior) return;
    open("");
    body = { review: prior };
  }
  if (change) {
    const r = report.value;
    if (
      !r?.version ||
      !r.receipt ||
      !r.items?.length ||
      r.code !== "preview" ||
      !confirmed.value ||
      confirmName.value !== name.value ||
      !password.value
    )
      return;
    pending.value = r.receipt;
    unresolved.value = r.items.map((item) => item.name);
    Object.assign(body, {
      confirmed: true,
      password: password.value,
      confirmName: confirmName.value,
      version: r.version,
    });
  }
  busy.value = true;
  reset();
  try {
    if (change && pending.value) sessionStorage.setItem(key, pending.value);
    const result = await request<Report>("zfs/delete", await write(body));
    report.value = result;
    if (result.code === "changed") {
      const old = new Map(before.map((item) => [item.name, item]));
      for (const item of result.items ?? []) {
        const previous = old.get(item.name);
        if (
          !previous ||
          previous.id !== item.id ||
          previous.state !== item.state ||
          previous.used !== item.used ||
          previous.clones !== item.clones ||
          previous.origin !== item.origin
        )
          differences.value.push(item.name);
        old.delete(item.name);
      }
      differences.value.push(...old.keys());
    }
    if (
      (change || action === "review") &&
      ["ok", "changed", "incomplete", "expired", "tooLarge"].includes(
        result.code,
      )
    ) {
      forget();
    }
    if (change || action === "review") emit("refresh");
  } catch (e) {
    failure.value = message(e);
    if (
      change &&
      e instanceof ApiError &&
      [400, 401, 403, 429].includes(e.status)
    ) {
      forget();
    }
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <ElButton v-if="pending" :disabled="busy" @click="run('review')">{{
    t("delReview")
  }}</ElButton>
  <ElButton v-if="pending" :disabled="busy" @click="forget">{{
    t("delForget")
  }}</ElButton>
  <ElDialog
    v-model="visible"
    width="min(780px,90vw)"
    :title="name ? t('deleteDataset') + ' · ' + name : t('delReview')"
    :close-on-click-modal="false"
    :show-close="!busy"
    :close-on-press-escape="!busy"
    @closed="reset"
  >
    <ElCheckbox
      v-if="name"
      v-model="recursive"
      :disabled="busy"
      @change="reset"
      >{{ t("deleteDatasetTree") }}</ElCheckbox
    >
    <p v-if="busy" role="status">{{ t("fetching") }}</p>
    <p v-if="failure" role="alert">{{ t(failure) }}</p>
    <template v-if="pending && !busy && !report?.items?.length">
      <p role="alert">{{ t("del_unknown") }}</p>
      <ul>
        <li v-for="target in unresolved" :key="target">
          {{ target }} · {{ t("unknown") }}
        </li>
      </ul>
    </template>
    <template v-if="report">
      <p role="status">{{ t("del_" + report.code) }}</p>
      <p v-if="differences.length" class="diff">
        {{ t("delDiff") }} · {{ differences.join(", ") }}
      </p>
      <p v-if="report.items?.[0]?.kind">{{ t("delUsed") }}</p>
      <ul>
        <li v-for="item in report.items" :key="item.name">
          <strong>{{ item.name }}</strong> ·
          {{ t(item.state === "unknown" ? "unknown" : "del_" + item.state) }}
          <template v-if="item.kind">
            · {{ t("del_" + item.kind) }} · {{ item.used }} B
            <span v-if="item.origin !== '-'">
              · {{ t("delOrigin") }} {{ item.origin }}</span
            >
            <span v-if="item.clones !== '-'">
              · {{ t("delClones") }} {{ item.clones }}</span
            >
          </template>
        </li>
      </ul>
      <div
        v-if="report.code === 'preview' && report.version && report.receipt"
        class="confirm"
      >
        <label
          >{{ t("delName") }}<ElInput v-model="confirmName" autocomplete="off"
        /></label>
        <label
          >{{ t("password")
          }}<ElInput
            v-model="password"
            type="password"
            autocomplete="current-password"
        /></label>
        <ElCheckbox v-model="confirmed">{{ t("delPermanent") }}</ElCheckbox>
      </div>
    </template>
    <template #footer>
      <ElButton :disabled="busy" @click="visible = false">{{
        t("cancel")
      }}</ElButton>
      <ElButton
        v-if="report?.code === 'preview'"
        type="danger"
        :disabled="busy || !confirmed || confirmName !== name || !password"
        @click="run('confirm')"
        >{{ t("deleteDataset") }}</ElButton
      >
      <ElButton
        v-else-if="name && !pending"
        :disabled="busy"
        type="primary"
        @click="run('preview')"
        >{{ t("delPreview") }}</ElButton
      >
    </template>
  </ElDialog>
</template>
<style scoped>
ul,
.diff {
  max-height: 25vh;
  overflow: auto;
  overflow-wrap: anywhere;
  padding-left: 20px;
}
li {
  margin-bottom: 6px;
}
.confirm {
  display: grid;
  gap: 8px;
}
</style>
