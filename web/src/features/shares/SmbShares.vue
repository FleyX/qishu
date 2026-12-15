<script setup lang="ts">
import DualAccess from "./DualAccess.vue";
import { computed, ref } from "vue";
import { useI18n } from "vue-i18n";
import { ElButton, ElCheckbox, ElDialog, ElInput } from "element-plus";
import "element-plus/theme-chalk/el-checkbox.css";
import { ApiError, request } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
import { messages } from "./messages";
type Post = paths["/api/shares"]["post"];
type Result = Post["responses"][200]["content"]["application/json"]["data"];
type Query = Post["requestBody"]["content"]["application/json"];
type Value = NonNullable<Query["share"]>["value"];
type Action = "shareCreate" | "shareUpdate" | "shareDelete";
const props = defineProps<{ data: Result }>();
const emit = defineEmits<{ complete: [notice: string] }>();
const { t } = useI18n({ messages });
const { t: common } = useI18n({ useScope: "global" });
const action = ref<Action>("shareCreate"),
  draft = ref<Value>(),
  target = ref(""),
  password = ref(""),
  preview = ref<Result>(),
  ticket = computed(() => preview.value?.ticket),
  shadowCheck = computed(() => preview.value?.shadowCheck),
  busy = ref(false),
  error = ref("");
const locked = computed(
  () => !!ticket.value || busy.value || action.value === "shareDelete",
);
const fields = [
  "name",
  "path",
  "comment",
  "createMask",
  "directoryMask",
  "readers",
  "writers",
] as const;
const valid = computed(() => {
  const s = draft.value;
  return (
    s &&
    s.name &&
    s.path &&
    (s.shadow === undefined ||
      /^(detect|utc|auto-[0-9a-f]{16})$/.test(s.shadow)) &&
    /^0[0-7]{3}$/.test(s.createMask) &&
    /^0[0-7]{3}$/.test(s.directoryMask) &&
    (s.readOnly ? s.readers.trim() : s.writers.trim())
  );
});
function open(a: Action, s?: Value) {
  action.value = a;
  draft.value = s
    ? { ...s }
    : {
        name: "",
        path: "",
        comment: "",
        browseable: true,
        readOnly: true,
        createMask: "0640",
        directoryMask: "0750",
        inherit: false,
        readers: "",
        writers: "",
      };
}
function clear() {
  preview.value = undefined;
  draft.value = undefined;
  target.value = password.value = error.value = "";
}
async function submit() {
  const value = draft.value,
    revision = props.data.shareRevision;
  if (!value || !revision || !valid.value || busy.value) return;
  const confirmed = !!ticket.value;
  if (confirmed && (target.value !== value.name || !password.value)) return;
  const q: Query = {
    action: action.value,
    share: {
      value: { ...value, writers: value.readOnly ? "" : value.writers },
      revision,
    },
  };
  if (confirmed)
    Object.assign(q, {
      confirmed,
      ticket: ticket.value,
      confirmTarget: target.value,
      password: password.value,
    });
  password.value = "";
  busy.value = true;
  error.value = "";
  try {
    const r = await request<Result>("shares", await write(q));
    if (!confirmed) {
      if (r.code === "preview" && r.ticket) {
        preview.value = r;
      } else if (r.shadowCheck)
        error.value = t("shadow_" + r.shadowCheck.state);
      else error.value = t("smbRejected");
    } else {
      clear();
      emit("complete", "result_share_" + r.code);
    }
  } catch (e) {
    if (
      confirmed &&
      (!(e instanceof ApiError) || e.status < 400 || e.status >= 500)
    ) {
      clear();
      emit("complete", "result_share_unknown");
    } else error.value = common(message(e));
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <section class="smb">
    <h3>{{ t("managedShares") }}</h3>
    <p
      v-if="data.smb?.service !== 'active' || !data.shareRevision"
      role="alert"
    >
      {{ t("unavailable") }}
    </p>
    <ElButton v-else @click="open('shareCreate')">{{
      common("shareCreate")
    }}</ElButton>
    <p v-if="data.shares?.length === 0">{{ t("none") }}</p>
    <article
      v-for="s in data.shares"
      :data-search-target="s.name"
      :key="s.name"
    >
      <strong>{{ s.name }}</strong> · {{ s.path }} · {{ s.comment }} ·
      {{ t(s.browseable ? "browseable" : "hidden") }}
      <p>
        {{ t("readers") }} · {{ s.readers || "—" }}　{{ t("writers") }} ·
        {{ s.writers || "—" }}
      </p>
      <p v-if="s.shadow">{{ t("shadow") }} · {{ s.shadow }}</p>
      <template v-if="data.smb?.service === 'active' && data.shareRevision">
        <ElButton @click="open('shareUpdate', s)">{{
          common("shareUpdate")
        }}</ElButton>
        <ElButton @click="open('shareDelete', s)">{{
          common("shareDelete")
        }}</ElButton>
      </template>
    </article>
    <ElDialog
      :model-value="!!draft"
      width="620px"
      top="4vh"
      :title="common(action)"
      :show-close="!busy"
      :close-on-click-modal="false"
      :close-on-press-escape="!busy"
      @close="clear"
    >
      <form v-if="draft" @submit.prevent="submit">
        <p>{{ t("smbRules") }}</p>
        <div class="fields">
          <label v-for="key in fields" :key="key"
            >{{ t(key) }}
            <ElInput
              v-model="draft[key]"
              :disabled="
                locked ||
                (key === 'name' && action !== 'shareCreate') ||
                (key === 'writers' && draft.readOnly)
              "
              :aria-label="t(key)"
              autocomplete="off"
            />
          </label>
        </div>
        <ElCheckbox v-model="draft.browseable" :disabled="locked">{{
          t("browseable")
        }}</ElCheckbox>
        <ElCheckbox
          v-model="draft.readOnly"
          :disabled="locked"
          @change="draft.writers = ''"
          >{{ t("readOnly") }}</ElCheckbox
        >
        <ElCheckbox v-model="draft.inherit" :disabled="locked">{{
          t("inherit")
        }}</ElCheckbox>
        <p v-if="draft.inherit">{{ t("inheritNote") }}</p>
        <div>
          <ElCheckbox
            :model-value="draft.shadow !== undefined"
            :disabled="locked"
            @change="
              (enabled) => {
                if (draft) draft.shadow = enabled ? 'detect' : undefined;
                error = '';
              }
            "
            >{{ t("shadow") }}</ElCheckbox
          >
          <template v-if="draft.shadow !== undefined">
            <p>{{ t("shadowNote") }}</p>
            <label v-if="action !== 'shareDelete' && !ticket"
              >{{ t("shadowFormat") }}
              <ElInput
                v-model="draft.shadow"
                :disabled="locked"
                :aria-label="t('shadowFormat')"
                @input="error = ''"
              />
            </label>
            <p v-if="ticket && shadowCheck?.state === 'ready'" role="status">
              {{
                t("shadow_ready", {
                  format: shadowCheck.format,
                  count: shadowCheck.count,
                  skipped: shadowCheck.skipped,
                })
              }}
            </p>
          </template>
        </div>
        <p v-if="ticket">{{ t("smbRisk") }}</p>
        <template v-if="ticket">
          <DualAccess
            v-if="preview"
            :data="preview"
            :path="draft.path"
            peer="nfs"
          />
          <label
            >{{ common("li_target", { name: draft.name })
            }}<ElInput v-model="target" autocomplete="off" :disabled="busy"
          /></label>
          <label
            >{{ common("password")
            }}<ElInput
              v-model="password"
              type="password"
              autocomplete="current-password"
              :disabled="busy"
          /></label>
        </template>
        <p v-if="error" role="alert">{{ error }}</p>
        <p v-if="busy" role="status">{{ t("reading") }}</p>
        <footer>
          <ElButton :disabled="busy" @click="clear">{{
            common("cancel")
          }}</ElButton>
          <ElButton
            native-type="submit"
            type="primary"
            :disabled="
              busy ||
              !valid ||
              (!!ticket && (target !== draft.name || !password))
            "
            >{{ common(ticket ? "li_apply" : "li_preview") }}</ElButton
          >
        </footer>
      </form>
    </ElDialog>
  </section>
</template>
<style scoped>
article {
  border-block-end: 1px solid var(--el-border-color);
  padding: 12px 0;
}
.fields {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 8px 14px;
}
.fields label:nth-child(3) {
  grid-column: 1/-1;
}
footer {
  margin-top: 16px;
  text-align: right;
}
form {
  max-height: 73vh;
  overflow: auto;
  padding: 4px;
}
</style>
