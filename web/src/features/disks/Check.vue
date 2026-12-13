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
const props = defineProps<{ name: string; fingerprint: string }>();
const { t } = useI18n();
const client = useQueryClient();
const ticket = ref(""),
  notice = ref(""),
  busy = ref(false);
const controls = ref<HTMLElement>();
async function focusFirst() {
  await nextTick();
  controls.value?.querySelector("button")?.focus();
}
function cancel() {
  if (!ticket.value) return;
  ticket.value = "";
  void focusFirst();
}
let disposed = false;
onBeforeUnmount(() => {
  disposed = true;
});
async function check() {
  if (busy.value) return;
  const body: Post["requestBody"]["content"]["application/json"] = {
    name: props.name,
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
    if (result.code === "ready" && result.ticket && !body.confirmed)
      ticket.value = result.ticket;
    else notice.value = "check_" + result.code;
  } catch (e) {
    notice.value =
      body.confirmed &&
      !(e instanceof ApiError && [401, 403].includes(e.status))
        ? "check_unknown"
        : message(e);
  } finally {
    if (body.confirmed || notice.value === "check_changed") {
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
</script>
<template>
  <div ref="controls" :aria-busy="busy" @keydown.esc="cancel">
    <p role="alert" v-if="ticket">{{ t("diskImpact", { name }) }}</p>
    <template v-if="ticket">
      <ElButton @click="cancel">{{ t("cancel") }}</ElButton>
      <ElButton @click="check">{{ t("diskAllow") }}</ElButton></template
    >
    <ElButton v-else :loading="busy" @click="check">{{
      t("diskCheck")
    }}</ElButton>
    <p role="status" v-if="notice">{{ name }} · {{ t(notice) }}</p>
  </div>
</template>
