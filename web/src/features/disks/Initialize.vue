<script setup lang="ts">
import "element-plus/theme-chalk/el-input.css";
import { ElButton, ElInput } from "element-plus";
import { ref, onBeforeUnmount } from "vue";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/disks/initialize"]["post"];
type Report = Endpoint["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ name: string; target: string }>();
const emit = defineEmits<{ refresh: [] }>();
const { t } = useI18n();
const report = ref<Report>(),
  busy = ref(false),
  notice = ref(""),
  password = ref(""),
  confirmName = ref("");
const controller = new AbortController();
function reset() {
  report.value = undefined;
  password.value = confirmName.value = notice.value = "";
}
onBeforeUnmount(() => {
  controller.abort();
  reset();
});
async function act(confirmed: boolean) {
  if (busy.value) return;
  busy.value = true;
  const body: Endpoint["requestBody"]["content"]["application/json"] = {
    change: {
      name: props.name,
      target: props.target,
      allowWake: true,
      confirmed,
      ticket: report.value?.ticket,
    },
    password: password.value,
    confirmName: confirmName.value,
  };
  reset();
  try {
    const signal = controller.signal;
    const result = await request<Report>("disks/initialize", {
      ...(await write(body, signal)),
      signal,
    });
    if (signal.aborted) return;
    if (
      !result ||
      !(
        confirmed
          ? ["complete", "changed", "blocked", "unknown", "unavailable"]
          : ["blank", "blocked", "preview", "unknown", "unavailable"]
      ).includes(result.code)
    )
      throw new Error();
    if (result.code === "preview") {
      if (
        !result.ticket ||
        !Array.isArray(result.signatures) ||
        !result.signatures.length
      )
        throw new Error();
      report.value = result;
    } else notice.value = "init_" + result.code;
  } catch (e) {
    notice.value =
      confirmed &&
      (!(e instanceof ApiError) ||
        (![400, 429].includes(e.status) && e.code !== "invalid_credentials"))
        ? "init_unknown"
        : message(e);
  } finally {
    busy.value = false;
    if (confirmed && !controller.signal.aborted) emit("refresh");
  }
}
defineExpose({ busy });
</script>
<template>
  <section :aria-busy="busy">
    <p class="risk">{{ t("initRisk") }}</p>
    <template v-if="report">
      <p>{{ name }} · {{ target }}</p>
      <ul>
        <li v-for="(s, i) in report.signatures" :key="i">{{ s }}</li>
      </ul>
      <label
        >{{ t("initName", { name })
        }}<ElInput v-model="confirmName" autocomplete="off"
      /></label>
      <label
        >{{ t("password")
        }}<ElInput
          v-model="password"
          type="password"
          autocomplete="current-password"
      /></label>
      <ElButton @click="reset">{{ t("cancel") }}</ElButton>
      <ElButton
        type="danger"
        :disabled="confirmName !== name || !password"
        @click="act(true)"
        >{{ t("initConfirm") }}</ElButton
      >
    </template>
    <ElButton v-else :loading="busy" @click="act(false)">{{
      t("initPreview")
    }}</ElButton>
    <p v-if="busy" role="status">{{ t("fetching") }}</p>
    <p v-if="notice" role="alert">{{ t(notice) }}</p>
  </section>
</template>
<style scoped>
.risk {
  border-inline-start: 3px solid var(--el-color-danger);
  padding-inline-start: 12px;
}
[role="alert"] {
  font-weight: 600;
}
label {
  display: block;
  max-width: 28rem;
  margin-block: 12px;
}
</style>
