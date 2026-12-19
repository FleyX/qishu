<script setup lang="ts">
import { reactive, ref, watch } from "vue";
import { ElButton, ElInput } from "element-plus";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/tasks/editor"]["post"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Credential = NonNullable<
  Endpoint["requestBody"]["content"]["application/json"]["credential"]
>;
const emit = defineEmits<{ denied: [] }>();
const props = defineProps<{
  name: string;
  direction: string;
  dataset: string;
}>();
const busy = defineModel<boolean>("busy", { required: true });
const { t } = useI18n();
const operation = ref<Credential["operation"]>("create");
const form = reactive({
  address: "",
  port: "22",
  user: "",
  hostKey: "",
  fingerprint: "",
});
const ticket = ref(""),
  state = ref(""),
  authorization = ref(""),
  notice = ref("");
function reset() {
  state.value = ticket.value = authorization.value = notice.value = "";
}
watch(
  [
    form,
    operation,
    () => props.name,
    () => props.direction,
    () => props.dataset,
  ],
  reset,
  { flush: "sync" },
);
async function submit() {
  if (busy.value) return;
  const revision = ticket.value;
  const credential: Credential = {
    operation: operation.value,
    name: props.name,
  };
  if (operation.value === "create")
    Object.assign(credential, form, {
      port: Number(form.port),
      dataset: props.dataset,
      direction: props.direction,
    });
  reset();
  busy.value = true;
  try {
    const out = await request<Result>(
      "tasks/editor",
      await write({
        action: revision ? "applyCredential" : "previewCredential",
        credential,
        confirmed: !!revision,
        draft: {
          name: "",
          user: "",
          script: "",
          reference: "",
          boot: 0,
          persistent: false,
          revision,
          calendar: "",
        },
      }),
    );
    if (revision) {
      authorization.value = out.authorization ?? "";
      notice.value = authorization.value
        ? "keyInstall"
        : "keyDone_" + operation.value;
    } else {
      ticket.value = out.draft.revision;
      state.value = out.credentialState ?? "";
      if (state.value === "incomplete") notice.value = "keyState_incomplete";
    }
  } catch (e) {
    if (e instanceof ApiError && [401, 403].includes(e.status)) emit("denied");
    if (
      e instanceof ApiError &&
      (e.code === "editor_unknown" || (revision && !e.status))
    ) {
      notice.value = "keyUnknown";
      return;
    }
    notice.value =
      e instanceof ApiError &&
      ["invalid_request", "editor_conflict", "editor_invalid"].includes(e.code)
        ? "keyFailed"
        : e instanceof ApiError &&
            [
              "editor_unavailable",
              "editor_peer_identity",
              "editor_peer_denied",
              "editor_peer_unavailable",
            ].includes(e.code)
          ? e.code
          : message(e);
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <section class="credential">
    <label
      >{{ t("keyAction") }}
      <select v-model="operation" :disabled="busy || !!ticket">
        <option
          v-for="op in [
            'create',
            'public',
            'activate',
            'test',
            'rotate',
            'unlink',
          ]"
          :key="op"
          :value="op"
        >
          {{ t("key_" + op) }}
        </option>
      </select></label
    >
    <template v-if="operation === 'create'">
      <p>{{ t("keyVerify") }}</p>
      <div class="fields">
        <label
          v-for="field in [
            'address',
            'port',
            'user',
            'hostKey',
            'fingerprint',
          ] as const"
          :key="field"
          >{{ t("key_" + field)
          }}<ElInput v-model="form[field]" :disabled="busy || !!ticket"
        /></label>
      </div>
    </template>
    <p v-if="operation === 'unlink'">{{ t("keyUnlink") }}</p>
    <p v-if="ticket" role="status">
      {{ t("key_" + operation) }} · {{ name }}
      <template v-if="state"> · {{ t("keyState_" + state) }}</template>
      <template v-if="operation === 'create'">
        · {{ direction === "push" ? t("repPush") : t("repPull") }} ·
        {{ dataset }} · {{ form.fingerprint }}</template
      >
    </p>
    <ElButton v-if="ticket" @click="reset">{{ t("cancel") }}</ElButton>
    <ElButton
      :disabled="busy || !name || (operation === 'create' && !dataset)"
      @click="submit"
      >{{ t(ticket ? "keyConfirm" : "keyPreview") }}</ElButton
    >
    <p v-if="notice" role="status">{{ t(notice) }}</p>
    <label v-if="authorization"
      >{{ t("keyLine")
      }}<ElInput
        type="textarea"
        :rows="4"
        readonly
        :model-value="authorization"
    /></label>
  </section>
</template>
<style scoped>
.credential {
  margin: 1rem 0;
  overflow-wrap: anywhere;
}

.fields {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 1rem;
  margin-bottom: 1rem;
}
select {
  color: var(--el-text-color-primary);
  background: var(--el-bg-color);
  padding: 0.4rem;
  margin: 0.5rem;
}
</style>
