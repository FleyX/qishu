<script setup lang="ts">
import { watch, computed, onBeforeUnmount, ref } from "vue";
import { useI18n } from "vue-i18n";
import { ElDialog, ElButton, ElInput } from "element-plus";
import { basicSetup } from "codemirror";
import { Compartment, EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { oneDark } from "@codemirror/theme-one-dark";
import { javascript } from "@codemirror/lang-javascript";
import { json } from "@codemirror/lang-json";
import { python } from "@codemirror/lang-python";
import { markdown } from "@codemirror/lang-markdown";
import { yaml } from "@codemirror/lang-yaml";
import { go } from "@codemirror/lang-go";
import { openSearchPanel } from "@codemirror/search";
import { unifiedMergeView } from "@codemirror/merge";
import { request, ApiError } from "../../api";
import { write } from "../auth/session";
import type { paths } from "../../openapi";
import { messages, editorPhrases } from "./messages";

type Endpoint = paths["/api/directories"]["post"];
type Query = Endpoint["requestBody"]["content"]["application/json"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ source: Query }>();
const emit = defineEmits<{
  close: [];
  saved: [];
  denied: [confirmed: boolean];
}>();
const { t, locale } = useI18n({ messages });
const full = props.source.path + "/" + props.source.relative;
const host = ref<HTMLElement>(),
  busy = ref(false),
  error = ref(""),
  name = ref(""),
  password = ref(""),
  confirm = ref("");
const original = ref<Result>(),
  review = ref<Result>(),
  pending = ref<Query>();
const conflict = computed(() => review.value?.code === "conflict");
const controller = new AbortController();
let view: EditorView | undefined;
const lock = new Compartment(),
  diff = new Compartment();
function language() {
  switch (full.split(".").pop()?.toLowerCase()) {
    case "js":
    case "jsx":
    case "ts":
    case "tsx":
      return javascript({
        typescript: /\.tsx?$/i.test(full),
        jsx: /x$/i.test(full),
      });
    case "json":
      return json();
    case "py":
      return python();
    case "md":
      return markdown();
    case "yml":
    case "yaml":
      return yaml();
    case "go":
      return go();
    default:
      return [];
  }
}
function normalized(text: string) {
  return text.replace(/^\uFEFF/, "").replaceAll("\r\n", "\n");
}
function format(text: string) {
  return (
    "UTF-8" +
    (text.startsWith("\uFEFF") ? " BOM" : "") +
    " · " +
    (text.includes("\r\n") ? "CRLF" : "LF")
  );
}
function mountEditor(text: string) {
  view?.destroy();
  view = new EditorView({
    parent: host.value,
    doc: normalized(text),
    extensions: [
      basicSetup,
      language(),
      document.documentElement.classList.contains("dark") ? oneDark : [],
      EditorState.phrases.of(locale.value === "zh-CN" ? editorPhrases : {}),
      EditorView.contentAttributes.of({
        "aria-label": t("draftText"),
        spellcheck: "false",
      }),
      diff.of([]),
      lock.of([]),
    ],
  });
}
function update() {
  const frozen = busy.value || !!review.value || error.value === "unknown";
  view?.dispatch({
    effects: [
      lock.reconfigure([
        EditorView.editable.of(!frozen),
        EditorState.readOnly.of(frozen),
      ]),
      diff.reconfigure(
        conflict.value
          ? unifiedMergeView({
              original: normalized(review.value!.text!),
              mergeControls: false,
            })
          : [],
      ),
    ],
  });
}
function back() {
  review.value = pending.value = undefined;
  password.value = confirm.value = error.value = "";
  update();
  view?.focus();
}
function preview(asCopy = false) {
  if (!view || !original.value) return;
  const draft = view.state.doc.toString();
  if (new TextEncoder().encode(draft).length > 65536) {
    error.value = "tooLarge";
    return;
  }
  void run({
    ...props.source,
    action: asCopy ? "saveTextAs" : "saveText",
    version: original.value.version,
    identity: original.value.identity,
    draft,
    destination: asCopy ? name.value : undefined,
  });
}
function commit() {
  if (!pending.value || !review.value) return;
  void run({
    ...pending.value,
    confirmed: true,
    ticket: review.value.ticket,
    ...(conflict.value
      ? {
          action: "overwriteText",
          password: password.value,
          confirm: confirm.value,
        }
      : {}),
  });
}
async function run(q: Query) {
  if (busy.value || controller.signal.aborted) return;
  busy.value = true;
  password.value = confirm.value = error.value = "";
  review.value = pending.value = undefined;
  update();
  try {
    const init = await write(q, controller.signal);
    if (controller.signal.aborted) return;
    const r = await request<Result>("directories", {
      ...init,
      signal: controller.signal,
    });
    if (controller.signal.aborted) return;
    const hasText = typeof r.text === "string" && !!r.identity && !!r.version;
    if (q.action === "openText" && r.code === "ok" && hasText) {
      original.value = r;
      mountEditor(r.text!);
    } else if (q.confirmed && r.code === "ok") emit("saved");
    else if (
      q.action !== "openText" &&
      r.ticket &&
      ((!q.confirmed && r.code === "preview") ||
        (r.code === "conflict" && hasText))
    ) {
      review.value = r;
      pending.value = {
        ...q,
        confirmed: undefined,
        password: undefined,
        confirm: undefined,
        ticket: undefined,
      };
    } else if (
      [
        "tooLarge",
        "unsupportedText",
        "stale",
        "space",
        "unknown",
        "failed",
      ].includes(r.code)
    )
      error.value = r.code;
    else if (["unsafe", "acl", "unverified"].includes(r.code))
      error.value = "readonly";
    else error.value = q.confirmed ? "unknown" : "failed";
  } catch (e) {
    if (controller.signal.aborted) return;
    if (
      q.action === "overwriteText" &&
      e instanceof ApiError &&
      e.status === 401 &&
      e.code === "invalid_credentials"
    )
      error.value = "checkPassword";
    else if (e instanceof ApiError && [401, 403].includes(e.status))
      emit("denied", !!q.confirmed);
    else
      error.value = q.confirmed
        ? e instanceof ApiError && [400, 409, 429].includes(e.status)
          ? "checkPassword"
          : "unknown"
        : "failed";
  } finally {
    busy.value = false;
    if (!controller.signal.aborted) {
      update();
      if (!review.value) view?.focus();
    }
  }
}
watch(
  host,
  (element) => {
    if (element) void run(props.source);
  },
  { once: true },
);
onBeforeUnmount(() => {
  controller.abort();
  view?.destroy();
});
</script>
<template>
  <ElDialog
    :model-value="true"
    width="min(90vw, 1480px)"
    top="4vh"
    :title="full"
    :close-on-click-modal="false"
    :close-on-press-escape="!original && !busy"
    :show-close="!original && !busy"
    @close="emit('close')"
  >
    <p v-if="busy" role="status">{{ t("busy") }}</p>
    <p v-if="error" role="alert">{{ t(error) }}</p>
    <p v-if="original">
      {{ t("draftText") }} · {{ format(original.text!) }}
      {{ original.text === "" ? t("emptyText") : "" }}
    </p>
    <p v-if="conflict" class="conflict" role="alert">
      {{ t("textConflict") }} {{ t("diskFormat") }} ·
      {{ format(review!.text!) }}
    </p>
    <div ref="host" class="editor"></div>
    <template v-if="original && !busy">
      <form v-if="review" @submit.prevent="commit">
        <template v-if="conflict">
          <label
            >{{ t("enterPath") }}<ElInput v-model="confirm" autocomplete="off"
          /></label>
          <label
            >{{ t("panelPassword")
            }}<ElInput
              v-model="password"
              type="password"
              autocomplete="current-password"
          /></label>
        </template>
        <p v-else-if="pending?.destination">
          {{ pending.destination }} · {{ review.next?.uid }} /
          {{ review.next?.gid }} · {{ review.next?.mode }}
        </p>
        <p v-else>{{ t("historyHint") }}</p>
        <ElButton @click="back">{{ t("backDraft") }}</ElButton>
        <ElButton
          v-if="conflict"
          @click="run({ ...source, identity: review?.identity })"
          >{{ t("reloadText") }}</ElButton
        >
        <ElButton
          native-type="submit"
          :type="conflict ? 'danger' : 'primary'"
          :disabled="conflict && (confirm !== full || !password)"
          >{{ t(conflict ? "overwriteText" : "commit") }}</ElButton
        >
      </form>
      <div v-if="!review || conflict" class="tools">
        <template v-if="!review"
          ><ElButton @click="view && openSearchPanel(view)">{{
            t("findText")
          }}</ElButton>
          <ElButton
            type="primary"
            :disabled="error === 'unknown'"
            @click="preview()"
            >{{ t("saveText") }}</ElButton
          ></template
        >
        <ElInput
          v-model="name"
          :aria-label="t('newName')"
          :placeholder="t('newName')"
          style="width: 14em"
        />
        <ElButton
          :disabled="!name || error === 'unknown'"
          @click="preview(true)"
          >{{ t("saveTextAs") }}</ElButton
        >
      </div>
    </template>
    <template #footer
      ><ElButton v-if="!busy" @click="emit('close')">{{
        t(original ? "discardText" : "back")
      }}</ElButton></template
    >
  </ElDialog>
</template>
<style scoped>
.conflict {
  padding: 12px;
  background: var(--el-color-warning-light-9);
  border-inline-start: 3px solid var(--el-color-warning);
}
.tools .el-input {
  flex: 1 1 16em;
}
.editor :deep(.cm-editor) {
  height: 40vh;
  border: 1px solid var(--el-border-color);
  font-size: 14px;
}
.editor :deep(.cm-scroller) {
  overflow: auto;
}
.tools,
form {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 12px;
}
label {
  flex: 1 1 14em;
}
</style>
