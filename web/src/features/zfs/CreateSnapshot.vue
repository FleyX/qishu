<script setup lang="ts">
import { ref, onBeforeUnmount } from "vue";
import { ElButton, ElDialog, ElInput, ElCheckbox } from "element-plus";
import "element-plus/theme-chalk/el-input.css";
import "element-plus/theme-chalk/el-checkbox.css";
import { useI18n } from "vue-i18n";
import { request } from "../../api";
import { message, write } from "../auth/session";
import type { paths } from "../../openapi";
type Route = paths["/api/zfs/snapshots/create"]["post"];
type Body = Route["requestBody"]["content"]["application/json"];
type Report = Route["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ dataset: string; reviewOnly?: boolean }>();
const emit = defineEmits<{ refresh: [] }>();
const { t } = useI18n();
const visible = ref(false),
  busy = ref(false),
  recursive = ref(false),
  review = ref(false);
const selected = ref(""),
  name = ref(""),
  failure = ref("");
const result = ref<Report>();
const key = "zfs.snapshot.review";
const receipt = ref("");
try {
  receipt.value = sessionStorage.getItem(key) ?? "";
} catch {
  failure.value = "sc_storage";
}
let active = true;
onBeforeUnmount(() => {
  active = false;
});
function open(check = false) {
  const now = new Date();
  const local = new Date(now.getTime() - now.getTimezoneOffset() * 60000);
  name.value =
    "manual-" +
    local.toISOString().slice(0, 19).replace(/[-:]/g, "").replace("T", "-");
  selected.value = props.dataset;
  recursive.value = false;
  review.value = check;
  result.value = undefined;
  failure.value = "";
  visible.value = true;
  if (check) void run();
}
async function run() {
  if (busy.value || (!review.value && props.reviewOnly)) return;
  const prior = result.value;
  const change = !review.value && prior?.code === "preview";
  const body: Body = change
    ? { confirmed: true, receipt: prior.receipt }
    : review.value
      ? { review: true, receipt: receipt.value }
      : {
          dataset: selected.value,
          name: name.value,
          recursive: recursive.value,
        };
  if (prior?.wake) body.wake = prior.wake;
  busy.value = true;
  failure.value = "";
  result.value = undefined;
  try {
    if (change) {
      if (!prior.receipt || !prior.items?.length) throw new Error();
      try {
        sessionStorage.setItem(key, prior.receipt);
        receipt.value = prior.receipt;
      } catch {
        failure.value = "sc_storage";
        return;
      }
    }
    const init = await write(body);
    if (!active) return;
    const r = await request<Report>("zfs/snapshots/create", init);
    if (!active) return;
    if (
      !r.code ||
      (review.value && r.code === "preview") ||
      (r.code === "preview" && (!r.receipt || !r.items?.length)) ||
      (r.code === "wake" && !r.wake)
    )
      throw new Error();
    result.value = r;
    if (change && r.code === "ok") {
      receipt.value = "";
      sessionStorage.removeItem(key);
    }
  } catch (e) {
    failure.value = message(e);
    if (change && prior.items)
      result.value = {
        ...prior,
        code: "unknown",
        receipt: undefined,
        items: prior.items.map((i) => ({ ...i, state: "unknown" })),
      };
  } finally {
    busy.value = false;
  }
}
function close() {
  visible.value = false;
  if (result.value?.code === "ok") emit("refresh");
  result.value = undefined;
}
</script>
<template>
  <ElButton v-if="!reviewOnly" @click="open()">{{ t("sc_create") }}</ElButton>
  <ElButton v-if="receipt" @click="open(true)">{{ t("sc_review") }}</ElButton>
  <ElDialog
    v-if="visible"
    :model-value="true"
    :title="t(review ? 'sc_review' : 'sc_create')"
    :show-close="!busy"
    :close-on-click-modal="false"
    :close-on-press-escape="!busy"
    @close="close"
  >
    <p v-if="failure" role="alert">{{ t(failure) }}</p>
    <p v-if="busy" role="status">{{ t("fetching") }}</p>
    <template v-else-if="result">
      <p role="status">{{ t("sc_" + result.code) }}</p>
      <p v-if="result.wake">{{ result.dataset }}</p>
      <ul>
        <li v-for="item in result.items" :key="item.dataset">
          {{ item.dataset }}@{{ result.name }} · {{ t("del_" + item.kind) }} ·
          {{ t("sc_" + item.state) }}
        </li>
      </ul>
    </template>
    <template v-else-if="!review">
      <label>{{ t("sc_dataset") }}<ElInput v-model="selected" /></label>
      <label>{{ t("sc_name") }}<ElInput v-model="name" /></label>
      <ElCheckbox v-model="recursive">{{ t("sc_recursive") }}</ElCheckbox>
    </template>
    <template #footer>
      <ElButton :disabled="busy" @click="close">{{ t("cancel") }}</ElButton>
      <ElButton
        v-if="
          !busy &&
          ((!result && !review) || result?.wake || result?.code === 'preview')
        "
        type="primary"
        :disabled="!result && (!selected || !name)"
        @click="run"
        >{{
          t(result?.wake ? "sc_allow" : result ? "sc_confirm" : "zvol_preview")
        }}</ElButton
      >
    </template>
  </ElDialog>
</template>
<style scoped>
label {
  display: block;
  margin-bottom: 1rem;
}
li {
  overflow-wrap: anywhere;
}
</style>
