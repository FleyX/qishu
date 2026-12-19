<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref } from "vue";
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { useQueryClient } from "@tanstack/vue-query";
import { request, ApiError } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Post = paths["/api/disks/check"]["post"];
type Reply = Post["responses"][200]["content"]["application/json"]["data"];
const emit = defineEmits<{ denied: [] }>();
const props = defineProps<{ name: string; fingerprint: string }>();
const { t } = useI18n();
const client = useQueryClient();
const ticket = ref(""),
  notice = ref(""),
  busy = ref(false);
const selected = ref<"short" | "long">();
const controls = ref<HTMLElement>();
async function focusFirst() {
  await nextTick();
  const action = ticket.value ? "cancel" : (selected.value ?? "read");
  controls.value
    ?.querySelector<HTMLButtonElement>(`[data-action="${action}"]`)
    ?.focus();
}
function cancel(event?: KeyboardEvent) {
  if (!ticket.value) return;
  event?.stopPropagation();
  ticket.value = "";
  void focusFirst();
}
let disposed = false;
onBeforeUnmount(() => {
  disposed = true;
});
async function check(test?: "short" | "long") {
  if (busy.value) return;
  if (!ticket.value) selected.value = test;
  const body: Post["requestBody"]["content"]["application/json"] = {
    name: props.name,
    test: selected.value,
    fingerprint: props.fingerprint,
  };
  if (ticket.value) {
    body.ticket = ticket.value;
    body.confirmed = true;
  }
  ticket.value = "";
  notice.value = "";
  busy.value = true;
  try {
    const init = await write(body);
    if (disposed) return;
    const result = await request<Reply>("disks/check", init);
    if (
      result.code === "ready" &&
      result.ticket &&
      selected.value &&
      !body.confirmed
    )
      ticket.value = result.ticket;
    else notice.value = "check_" + result.code;
  } catch (e) {
    if (e instanceof ApiError && [401, 403].includes(e.status)) {
      emit("denied");
    }
    notice.value =
      body.confirmed &&
      !(e instanceof ApiError && [401, 403].includes(e.status))
        ? "check_unknown"
        : message(e);
  } finally {
    if (
      !disposed &&
      (!body.test || body.confirmed || notice.value === "check_changed")
    ) {
      await Promise.all(
        ["monitor", "disks"].map((key) =>
          client.invalidateQueries({ queryKey: [key] }),
        ),
      );
    }
    busy.value = false;
    await focusFirst();
  }
}
defineExpose({ busy });
</script>
<template>
  <div ref="controls" :aria-busy="busy" @keydown.esc="cancel">
    <p role="alert" class="risk" v-if="ticket">
      {{ t("testImpact", { name, kind: t("test_" + selected) }) }}
    </p>
    <template v-if="ticket">
      <ElButton data-action="cancel" @click="cancel()">{{
        t("cancel")
      }}</ElButton>
      <ElButton @click="check()">{{ t("diskAllow") }}</ElButton></template
    >
    <template v-else
      ><ElButton data-action="read" :loading="busy" @click="check()">{{
        t("diskCheck")
      }}</ElButton>
      <ElButton data-action="short" :disabled="busy" @click="check('short')">{{
        t("diskShort")
      }}</ElButton>
      <ElButton data-action="long" :disabled="busy" @click="check('long')">{{
        t("diskLong")
      }}</ElButton></template
    >
    <p role="status" v-if="notice">{{ name }} · {{ t(notice) }}</p>
  </div>
</template>
<style scoped>
.risk {
  border-inline-start: 3px solid var(--el-color-warning);
  padding-inline-start: 12px;
}
</style>
