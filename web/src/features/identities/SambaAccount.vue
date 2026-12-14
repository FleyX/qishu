<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { ElButton, ElInput, ElDialog } from "element-plus";
import { ApiError, request } from "../../api";
import { message, write } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/identities"]["post"];
type Query = Endpoint["requestBody"]["content"]["application/json"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
type User = NonNullable<Result["users"]>[number];
type Action = Extract<Query["action"], `samba${string}`>;
const props = defineProps<{ user: User }>();
const emit = defineEmits<{ refresh: [] }>();
const { t } = useI18n();
const open = ref(false),
  busy = ref(false),
  problem = ref("");
const action = ref<Action>(),
  preview = ref<Result>(),
  report = ref<Result>();
const target = ref(""),
  panelPassword = ref(""),
  newPassword = ref("");
const state = computed(() => props.user.samba ?? "unknown");
const actions = computed<Action[]>(() => {
  switch (state.value) {
    case "absent":
      return ["sambaCreate"];
    case "enabled":
      return ["sambaDisable", "sambaPassword", "sambaDelete"];
    case "disabled":
      return ["sambaEnable", "sambaPassword", "sambaDelete"];
    default:
      return [];
  }
});
watch(state, () => {
  if (preview.value && !busy.value) {
    clear();
    problem.value = "li_conflict";
  }
});
const needsPassword = computed(
  () => action.value === "sambaCreate" || action.value === "sambaPassword",
);
const ready = computed(() => {
  const size = new TextEncoder().encode(newPassword.value).length;
  return (
    preview.value?.ticket &&
    target.value === props.user.name &&
    panelPassword.value &&
    (!needsPassword.value || (size >= 8 && size <= 128))
  );
});
function clear() {
  newPassword.value = panelPassword.value = target.value = "";
  preview.value = action.value = undefined;
  problem.value = "";
}
function close() {
  open.value = false;
  clear();
  report.value = undefined;
}
watch(() => [props.user.name, props.user.id], close);
async function send(next: Action, apply = false) {
  if (busy.value || !actions.value.includes(next) || (apply && !ready.value))
    return;
  action.value = next;
  const q: Query = { action: next, name: props.user.name, id: props.user.id };
  if (apply) {
    q.ticket = preview.value?.ticket;
    q.confirmTarget = target.value;
    q.password = panelPassword.value;
    if (needsPassword.value) q.sambaPassword = newPassword.value;
  }
  busy.value = true;
  newPassword.value = panelPassword.value = "";
  problem.value = "";
  try {
    const result = await request<Result>("identities", await write(q));
    if (
      !apply &&
      result.code === "preview" &&
      result.ticket &&
      result.samba === state.value
    ) {
      preview.value = result;
      return;
    }
    clear();
    if (apply && ["ok", "failed", "unknown", "partial"].includes(result.code))
      report.value = result;
    else
      problem.value =
        "li_" + (result.code === "preview" ? "conflict" : result.code);
    emit("refresh");
  } catch (e) {
    clear();
    if (
      apply &&
      (!(e instanceof ApiError) ||
        e.status === 0 ||
        e.status >= 500 ||
        e.code === "invalid_response")
    ) {
      report.value = { code: "unknown" };
      emit("refresh");
    } else problem.value = message(e);
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <ElButton
    link
    type="primary"
    :aria-label="t('li_samba') + ' ' + user.name"
    @click="open = true"
    >{{ t("li_samba") }} · {{ t("li_samba_" + state) }}</ElButton
  >
  <ElDialog
    v-if="open"
    :model-value="true"
    width="540px"
    :title="t('li_samba') + ' · ' + user.name"
    :show-close="!busy"
    :close-on-press-escape="!busy"
    :close-on-click-modal="false"
    @close="close"
  >
    <p>
      UID {{ user.id }} · {{ t("li_primary") }} {{ user.primary }} ·
      {{ t("li_extra") }} {{ user.extra.join(", ") || "—" }}
    </p>
    <p>
      {{ t("li_samba_" + (report?.samba ?? state)) }} ·
      {{ t("li_sambaImpact") }}
    </p>
    <p v-if="state === 'unknown'" role="alert">
      {{ t("li_sambaUnavailable") }}
    </p>
    <p v-if="problem" role="alert">{{ t(problem) }}</p>
    <div v-if="report" role="status">
      <strong>{{ t("li_" + report.code) }}</strong>
      <p v-if="report.applied?.length">
        {{ t("li_applied") }}
        {{ report.applied.map((k) => t("li_" + k)).join(", ") }}
      </p>
      <p v-if="report.missing?.length">
        {{ t("li_missing") }}
        {{ report.missing.map((k) => t("li_" + k)).join(", ") }}
      </p>
      <p v-if="report.code !== 'ok'">{{ t("li_sambaRecover") }}</p>
    </div>
    <form v-else-if="preview && action" @submit.prevent="send(action, true)">
      <strong>{{ t("identity_" + action) }}</strong>
      <p v-if="action === 'sambaDelete'" role="alert">
        {{ t("li_sambaDelete") }}
      </p>
      <label v-if="needsPassword"
        >{{ t("li_sambaNew")
        }}<ElInput
          type="password"
          autocomplete="new-password"
          v-model="newPassword"
          :disabled="busy"
      /></label>
      <label
        >{{ t("li_target", { name: user.name })
        }}<ElInput autocomplete="off" v-model="target" :disabled="busy"
      /></label>
      <label
        >{{ t("editor_password")
        }}<ElInput
          type="password"
          autocomplete="current-password"
          v-model="panelPassword"
          :disabled="busy"
      /></label>
      <ElButton :disabled="busy" @click="clear">{{ t("cancel") }}</ElButton>
      <ElButton
        native-type="submit"
        type="primary"
        :disabled="!ready"
        :loading="busy"
        >{{ t("li_apply") }}</ElButton
      >
    </form>
    <template v-else>
      <ElButton
        v-for="item in actions"
        :key="item"
        :loading="busy && item === action"
        :disabled="busy"
        :type="item === 'sambaDelete' ? 'danger' : 'default'"
        @click="send(item)"
        >{{ t("identity_" + item) }}</ElButton
      >
    </template>
  </ElDialog>
</template>
<style scoped>
label {
  display: block;
  margin: 12px 0;
}
</style>
