<script setup lang="ts">
import { ref, onUnmounted } from "vue";
import { ElButton, ElInput } from "element-plus";
import { useI18n } from "vue-i18n";
import { download, request, ApiError } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";

type API = paths["/api/backups"]["post"];
type Input = API["requestBody"]["content"]["application/json"];
type Data = API["responses"][200]["content"]["application/json"]["data"];
const { t, locale } = useI18n();
const state = ref<Data>(),
  busy = ref(false),
  notice = ref(""),
  error = ref(""),
  password = ref(""),
  history = ref(false),
  recipient = ref(""),
  keyFile = ref<File>(),
  checked = ref("");
const controller = new AbortController();
onUnmounted(() => controller.abort());
function save(name: string, blob: Blob) {
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}
function bytes(data?: string) {
  if (!data) throw new Error();
  const raw = atob(data);
  const result = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) result[i] = raw.charCodeAt(i);
  return result;
}
async function call(input: Input) {
  const result = await request<Data>("backups", {
    ...(await write(input)),
    signal: controller.signal,
  });
  if (
    typeof result.recipient !== "string" ||
    !Array.isArray(result.files) ||
    !result.files.every(
      (file) =>
        typeof file === "string" &&
        /^panel-\d{13}-(core|history)-[a-f0-9]{64}\.age$/.test(file),
    ) ||
    (input.action === "activate" && result.recipient !== input.recipient) ||
    (input.action === "create" &&
      (!result.files.length || result.recipient !== input.recipient))
  )
    throw new Error();
  return result;
}
async function run(action: Input["action"] | "generate", file?: string) {
  if (busy.value) return;
  busy.value = true;
  notice.value = error.value = checked.value = "";
  const current = password.value;
  password.value = "";
  try {
    if (action === "generate") {
      const age = await import("age-encryption");
      const key = await age.generateX25519Identity();
      recipient.value = await age.identityToRecipient(key);
      keyFile.value = undefined;
      if (!controller.signal.aborted)
        save("qishu-recovery.txt", new Blob([key + "\n"]));
      return;
    }
    let input: Input = { action };
    if (action === "activate") {
      const age = await import("age-encryption");
      const selected = keyFile.value;
      if (!selected || selected.size > 256) throw new Error();
      const key = (await selected.text()).trim();
      if ((await age.identityToRecipient(key)) !== recipient.value)
        throw new Error();
      const sample = await call({
        action: "challenge",
        recipient: recipient.value,
      });
      const decrypt = new age.Decrypter();
      decrypt.addIdentity(key);
      const proof = await decrypt.decrypt(bytes(sample.ciphertext), "text");
      input = { action, recipient: recipient.value, proof, password: current };
    } else if (action === "create")
      input = {
        action,
        recipient: state.value?.recipient,
        history: history.value,
      };
    else if (file) input = { action, file };
    if (action === "download" && file) {
      const blob = await download("backups", {
        ...(await write(input)),
        signal: controller.signal,
      });
      if (!controller.signal.aborted) save(file, blob);
      return;
    }
    const result = await call(input);
    if (controller.signal.aborted) return;
    state.value = { recipient: result.recipient, files: result.files };
    if (action === "activate") {
      notice.value = "backupVerified";
      keyFile.value = undefined;
    }
    if (action === "create") notice.value = "backupCreated";
    if (file) {
      checked.value = file;
      if (result.checked !== true) error.value = "backupBad";
      else notice.value = "backupGood";
    }
  } catch (e) {
    if (
      e instanceof ApiError &&
      [401, 403].includes(e.status) &&
      e.code !== "invalid_credentials"
    ) {
      state.value = undefined;
      keyFile.value = undefined;
    }
    error.value =
      e instanceof ApiError
        ? e.code === "backup_bad"
          ? "backupBad"
          : [0, 401, 403, 429].includes(e.status)
            ? message(e)
            : "backupFailed"
        : action === "activate"
          ? "backupMismatch"
          : "backupFailed";
  } finally {
    busy.value = false;
  }
}
function toggle(e: Event) {
  if ((e.target as HTMLDetailsElement).open) run("list");
}
</script>
<template>
  <details class="q-panel" @toggle="toggle">
    <summary>{{ t("backupTitle") }}</summary>
    <p>{{ t("backupScope") }}</p>
    <ElButton :disabled="busy" @click="run('list')">{{
      t("refresh")
    }}</ElButton>
    <p v-if="busy" role="status">{{ t("backupBusy") }}</p>
    <p v-if="error" role="alert">{{ checked.slice(-16) }} {{ t(error) }}</p>
    <p v-if="notice" role="status">{{ checked.slice(-16) }} {{ t(notice) }}</p>
    <template v-if="state">
      <template v-if="!state.recipient">
        <p>{{ t("backupWarn") }}</p>
        <ElButton :disabled="busy" @click="run('generate')">{{
          t("backupGenerate")
        }}</ElButton>
        <form
          v-if="recipient"
          :key="recipient"
          @submit.prevent="run('activate')"
        >
          <label
            >{{ t("backupSelect") }}
            <input
              type="file"
              :disabled="busy"
              @change="
                keyFile = ($event.target as HTMLInputElement).files?.[0]
              "
          /></label>
          <ElInput
            v-model="password"
            type="password"
            autocomplete="current-password"
            :disabled="busy"
            :placeholder="t('password')"
            :aria-label="t('password')"
          />
          <ElButton
            native-type="submit"
            :disabled="busy || !keyFile || !password"
            >{{ t("backupVerify") }}</ElButton
          >
        </form>
      </template>
      <template v-else>
        <p>
          {{ t("backupKey") }} · <code>{{ state.recipient }}</code>
        </p>
        <label
          ><input v-model="history" type="checkbox" :disabled="busy" />
          {{ t("backupHistory") }}</label
        >
        <ElButton type="primary" :disabled="busy" @click="run('create')">{{
          t("backupCreate")
        }}</ElButton>
      </template>
      <p v-if="!state.files.length">{{ t("backupEmpty") }}</p>
      <div v-for="file in state.files" :key="file" class="copy">
        <span :title="file"
          >{{ new Date(Number(file.split("-")[1])).toLocaleString(locale) }} ·
          {{ t(file.includes("-history-") ? "backupHistory" : "backupCore") }} ·
          {{ file.slice(-16) }}</span
        >
        <ElButton :disabled="busy" @click="run('check', file)">{{
          t("backupCheck")
        }}</ElButton>
        <ElButton :disabled="busy" @click="run('download', file)">{{
          t("backupDownload")
        }}</ElButton>
      </div>
    </template>
  </details>
</template>
<style scoped>
details {
  margin-top: var(--q-gap);
  overflow-wrap: anywhere;
}
p {
  max-width: 710px;
}
.copy {
  border-top: 1px solid var(--el-border-color);
  padding-top: 12px;
}
.copy span {
  margin-right: auto;
}
summary {
  cursor: pointer;
  font-weight: 600;
}
form,
.copy {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
  margin-top: 16px;
}
.el-input {
  width: 200px;
}
label {
  margin-right: 12px;
}
</style>
