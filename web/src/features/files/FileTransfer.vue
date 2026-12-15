<script setup lang="ts">
import { ref, onBeforeUnmount } from "vue";
import { ElDialog, ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { ApiError, request, sendFile, saveFile } from "../../api";
import { write, message } from "../auth/session";
import { messages } from "./messages";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/directories"]["post"];
type Query = Endpoint["requestBody"]["content"]["application/json"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Entry = NonNullable<Result["entries"]>[number];
const props = defineProps<{ directory: Query; identity: string }>();
const emit = defineEmits<{ lost: [reason: string]; changed: [] }>();
const { t } = useI18n({ messages });
const visible = ref(false),
  entry = ref<Entry>(),
  file = ref<File>(),
  conflict = ref<Query["conflict"]>("skip"),
  status = ref(""),
  running = ref(false),
  loaded = ref(0),
  preview = ref<Result>(),
  query = ref<Query>();
let controller: AbortController | undefined;
function open(item?: Entry) {
  entry.value = item;
  file.value = preview.value = undefined;
  conflict.value = "skip";
  status.value = "";
  loaded.value = 0;
  visible.value = true;
}
defineExpose({ open });
function cancel() {
  controller?.abort();
  controller = undefined;
  running.value = false;
  preview.value = undefined;
  status.value = entry.value ? "cancelled" : "checkCancelled";
}
onBeforeUnmount(cancel);
function choose(e: Event) {
  file.value = (e.target as HTMLInputElement).files?.[0];
  status.value = "";
  preview.value = undefined;
}
async function start() {
  if (running.value) return;
  const c = (controller = new AbortController());
  const signal = c.signal;
  const item = entry.value,
    source = file.value;
  const { path, revision, relative } = props.directory;
  running.value = true;
  loaded.value = 0;
  status.value = "";
  let sending = false;
  try {
    const picker = (
      window as Window & {
        showSaveFilePicker?: (o: {
          suggestedName: string;
        }) => Promise<FileSystemFileHandle>;
      }
    ).showSaveFilePicker;
    if (item && (!window.isSecureContext || !picker)) {
      status.value = "unsupported";
      return;
    }
    const handle = item
      ? await picker!({ suggestedName: item.name })
      : undefined;
    signal.throwIfAborted();
    if (!item && source && !preview.value) {
      let identity = props.identity;
      if (!relative) {
        const init = await write({ action: "browse", path, revision }, signal);
        const list = await request<Result>("directories", { ...init, signal });
        if (!list.identity || list.code !== "ok") throw new Error();
        identity = list.identity;
      }
      const q: Query = {
        action: "upload",
        path,
        revision,
        relative,
        identity,
        size: source.size,
        destination: source.name,
        conflict: conflict.value,
      };
      const init = await write(q, signal);
      const result = await request<Result>("directories", { ...init, signal });
      signal.throwIfAborted();
      if (result.code === "skipped") {
        status.value = "skipped";
        return;
      }
      if (result.code !== "preview" || !result.ticket || !result.destination)
        throw new Error();
      query.value = q;
      preview.value = result;
      return;
    }
    const q = item
      ? {
          action: "download",
          path,
          revision,
          relative: [relative, item.name].filter(Boolean).join("/"),
          identity: item.identity,
          size: item.size,
        }
      : { ...query.value, confirmed: true, ticket: preview.value?.ticket };
    const init = await write(q, signal);
    signal.throwIfAborted();
    const headers = {
      ...init.headers,
      "Content-Type": "application/octet-stream",
      "X-Qishu-Transfer": encodeURIComponent(init.body),
    };
    const progress = (n: number) => {
      if (!signal.aborted) loaded.value = n;
    };
    if (item && handle)
      await saveFile(handle, item.size, headers, signal, progress);
    else if (source) {
      sending = true;
      const code = await sendFile(source, headers, signal, progress);
      signal.throwIfAborted();
      if (code !== "ok") {
        preview.value = undefined;
        status.value =
          code === "space"
            ? "space"
            : code === "unknown"
              ? "unknown"
              : "transferFailed";
        return;
      }
    }
    signal.throwIfAborted();
    status.value = "complete";
  } catch (e) {
    if (signal.aborted) return;
    if (e instanceof ApiError && [401, 403].includes(e.status)) {
      emit("lost", sending ? t("uploadLost") : message(e));
      return;
    }
    preview.value = undefined;
    status.value = sending
      ? "unknown"
      : e instanceof DOMException && e.name === "AbortError"
        ? "cancelled"
        : "transferFailed";
  } finally {
    if (controller === c) {
      controller = undefined;
      running.value = false;
      c.abort();
    }
  }
}
</script>
<template>
  <ElDialog
    v-model="visible"
    :title="t(entry ? 'download' : 'upload')"
    width="480px"
    destroy-on-close
    :close-on-click-modal="false"
    @close="running && cancel()"
    @closed="!entry && status === 'complete' && emit('changed')"
  >
    <template v-if="!entry">
      <label
        >{{ t("file") }}
        <input type="file" :disabled="running || !!preview" @change="choose"
      /></label>
      <label
        >{{ t("conflict") }}
        <select
          v-model="conflict"
          :disabled="running || !!preview"
          @change="status = ''"
        >
          <option
            v-for="policy in ['skip', 'rename', 'overwrite']"
            :key="policy"
            :value="policy"
          >
            {{ t(policy) }}
          </option>
        </select></label
      >
    </template>
    <p v-if="entry || preview">
      {{
        [
          directory.path,
          directory.relative,
          entry?.name ?? preview?.destination,
        ]
          .filter(Boolean)
          .join("/")
      }}
    </p>
    <p v-if="preview?.current">{{ t("historyWarning") }}</p>
    <div v-if="running" role="status">
      {{ t("transferring") }} {{ loaded }} / {{ entry?.size ?? file?.size }} B
      <progress
        :aria-label="t('transferring')"
        :max="entry?.size || file?.size || 1"
        :value="loaded"
      />
    </div>
    <p v-if="status" role="status">{{ t(status) }}</p>
    <template #footer>
      <ElButton v-if="running" @click="cancel">{{
        t("stopTransfer")
      }}</ElButton>
      <ElButton
        v-else-if="!['complete', 'skipped', 'unsupported'].includes(status)"
        type="primary"
        :disabled="!entry && !file"
        @click="start"
        >{{
          t(
            status
              ? "retryTransfer"
              : entry
                ? "download"
                : preview
                  ? "commit"
                  : "review",
          )
        }}</ElButton
      >
    </template>
  </ElDialog>
</template>
<style scoped>
label {
  display: block;
  margin-bottom: 16px;
}
p {
  overflow-wrap: anywhere;
}
select,
input {
  color: inherit;
  background: var(--el-bg-color);
  max-width: 100%;
}
progress {
  display: block;
  width: 100%;
  margin-top: 8px;
}
</style>
