<script setup lang="ts">
import { onBeforeUnmount, computed, ref } from "vue";
import { ElButton, ElDialog, ElInput } from "element-plus";
import "element-plus/theme-chalk/el-dialog.css";
import "element-plus/theme-chalk/el-input.css";
import { useI18n } from "vue-i18n";
import { ApiError, request } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/zfs/volumes"]["post"];
type Query = Endpoint["requestBody"]["content"]["application/json"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
const { t } = useI18n();
const controller = new AbortController();
const { signal } = controller;
onBeforeUnmount(() => controller.abort());
const props = defineProps<{
  name: string;
  grow: boolean;
  parents: string[];
}>();
const emit = defineEmits<{ close: []; refresh: [] }>();
const parent = ref(props.name);
const leaf = ref(""),
  size = ref(""),
  busy = ref(false),
  notice = ref(""),
  preview = ref<Result>();
const target = computed(() =>
  props.grow ? props.name : parent.value + "/" + leaf.value,
);
const valid = computed(
  () =>
    !!parent.value &&
    (props.grow || /^[A-Za-z0-9_][A-Za-z0-9_.:-]*$/.test(leaf.value)) &&
    target.value.length < 256 &&
    /^[1-9]\d*$/.test(size.value) &&
    Number(size.value) < 2 ** 43,
);
const done = computed(() =>
  ["zvol_success", "zvol_unknown"].includes(notice.value),
);
async function submit() {
  if (busy.value || !valid.value || done.value) return;
  const ticket = preview.value?.ticket;
  const q: Query = {
    action: props.grow ? "grow" : "create",
    name: target.value,
    mib: Number(size.value),
    ...(ticket ? { ticket, confirmed: true } : {}),
  };
  busy.value = true;
  notice.value = "";
  try {
    const result = await request<Result>("zfs/volumes", {
      ...(await write(q, signal)),
      signal,
    });
    if (
      result.code !== "ok" ||
      result.target !== String(BigInt(q.mib) * 1048576n) ||
      (!ticket && !result.ticket)
    )
      throw new Error();
    if (ticket) {
      notice.value = "zvol_success";
      emit("refresh");
    } else preview.value = result;
  } catch (e) {
    preview.value = undefined;
    notice.value =
      e instanceof ApiError && e.code.startsWith("zvol_")
        ? e.code
        : ticket && (!(e instanceof ApiError) || !e.status || e.status >= 500)
          ? "zvol_unknown"
          : message(e);
    if (ticket) emit("refresh");
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <ElDialog
    :model-value="true"
    :title="t(grow ? 'zvol_grow' : 'zvol_create')"
    width="540px"
    :show-close="!busy"
    :close-on-click-modal="false"
    :close-on-press-escape="!busy"
    @close="emit('close')"
  >
    <p style="overflow-wrap: anywhere">{{ target }}</p>
    <template v-if="!preview">
      <label v-if="!grow"
        >{{ t("dsParent")
        }}<select
          style="
            max-width: 100%;
            color: var(--el-text-color-primary);
            background: var(--el-bg-color);
          "
          v-model="parent"
          :disabled="busy || done"
        >
          <option disabled value="">—</option>
          <option v-for="p in parents" :key="p">{{ p }}</option>
        </select></label
      >
      <label v-if="!grow"
        >{{ t("zvol_name") }}<ElInput v-model="leaf" :disabled="busy || done"
      /></label>
      <label
        >{{ t("zvol_sizeLabel")
        }}<ElInput v-model="size" inputmode="numeric" :disabled="busy || done"
      /></label>
    </template>
    <template v-else>
      <p>{{ t("zvol_capacity", preview) }}</p>
      <p>{{ t("zvol_impact") }}</p>
    </template>
    <p v-if="notice" role="alert">{{ t(notice) }}</p>
    <template #footer>
      <ElButton :disabled="busy" @click="emit('close')">{{
        t(done ? "zvol_close" : "cancel")
      }}</ElButton>
      <ElButton
        v-if="!done"
        :key="preview ? 'confirm' : 'preview'"
        type="primary"
        :disabled="!valid"
        :loading="busy"
        @click="submit"
        >{{ t(preview ? "confirm" : "zvol_preview") }}</ElButton
      >
    </template>
  </ElDialog>
</template>
