<script setup lang="ts">
import { ref, onBeforeUnmount } from "vue";
import { ElButton, ElInput } from "element-plus";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/zfs/encryption"]["post"];
type Body = Endpoint["requestBody"]["content"]["application/json"];
type Report = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Mode = Body["change"]["mode"];
const { t } = useI18n();
const emit = defineEmits<{ refresh: [] }>();
const name = ref(""),
  password = ref(""),
  confirmName = ref(""),
  passphrase = ref(""),
  repeat = ref(""),
  notice = ref(""),
  busy = ref(false),
  report = ref<Report>(),
  preview = ref<Body["change"]>();
const controller = new AbortController();
function clear() {
  password.value =
    confirmName.value =
    passphrase.value =
    repeat.value =
    notice.value =
      "";
  preview.value = report.value = undefined;
}
onBeforeUnmount(() => {
  controller.abort();
  clear();
});
const actions = ["status", "create", "load", "unload", "change"] as const;
async function run(mode: Mode) {
  if (busy.value || !name.value) return;
  const expected = preview.value;
  const body: Body = expected
    ? {
        change: expected,
        password: password.value,
        confirmName: confirmName.value,
        passphrase: passphrase.value,
      }
    : { change: { mode, name: name.value, allowWake: true } };
  clear();
  busy.value = true;
  const signal = controller.signal;
  try {
    const r = await request<Report>("zfs/encryption", {
      ...(await write(body, signal)),
      signal,
    });
    if (signal.aborted) return;
    if (
      !r ||
      ![
        "checked",
        "preview",
        "complete",
        "unknown",
        "unsupported",
        "changed",
        "blocked",
        "busy",
        "shared",
        "mounted",
        "tasks",
        "unavailable",
      ].includes(r.code)
    )
      throw new Error();
    if (["preview", "complete", "checked"].includes(r.code)) {
      if (
        !r.poolId ||
        !r.state ||
        r.code !==
          (expected ? "complete" : mode === "status" ? "checked" : "preview")
      )
        throw new Error();
      if (r.code === "preview") {
        if (!r.ticket) throw new Error();
        preview.value = { ...body.change, ticket: r.ticket, confirmed: true };
      }
      if (r.code === "complete") {
        if (
          r.root !== name.value ||
          !r.id ||
          r.state !== (mode === "unload" ? "unavailable" : "available")
        )
          throw new Error();
        emit("refresh");
      }
    }
    report.value = r;
    notice.value = [
      "blocked",
      "busy",
      "changed",
      "shared",
      "mounted",
      "tasks",
      "unavailable",
    ].includes(r.code)
      ? "transfer_" + r.code
      : "key_" + r.code;
  } catch (e) {
    if (signal.aborted) return;
    clear();
    // 写入后的会话复核也会返回 401 或 403，只有执行前的明确拒绝可排除写入。
    const rejected =
      e instanceof ApiError &&
      ((e.status === 401 && e.code === "invalid_credentials") ||
        (e.status === 400 &&
          ["invalid_request", "confirmation_required"].includes(e.code)) ||
        (e.status === 429 && e.code === "rate_limited"));
    notice.value = expected && !rejected ? "key_unknown" : message(e);
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <details
    :aria-busy="busy"
    @toggle="!($event.target as HTMLDetailsElement).open && !busy && clear()"
  >
    <summary>{{ t("key_title") }}</summary>
    <p>{{ t("key_risk") }}</p>
    <label
      >{{ t("key_target")
      }}<ElInput v-model="name" :disabled="busy || !!preview" @input="clear"
    /></label>
    <p v-if="busy" role="status">{{ t("fetching") }}</p>
    <p v-if="notice" role="alert">{{ t(notice) }}</p>
    <p v-if="report?.state">
      {{ name }} · {{ t("key_state_" + report.state) }} · {{ t("key_root") }}
      {{ report.root || "—" }} · {{ t("key_ids") }} {{ report.poolId }} /
      {{ report.id || "—" }}
    </p>
    <div v-if="!preview">
      <ElButton
        v-for="action in actions"
        :key="action"
        :disabled="!name || busy"
        @click="run(action)"
        >{{
          t(action === "create" ? "key_encrypted_create" : "key_" + action)
        }}</ElButton
      >
    </div>
    <template v-else>
      <strong
        >{{
          t(
            preview.mode === "create"
              ? "key_encrypted_create"
              : "key_" + preview.mode,
          )
        }}
        · {{ preview.name }}</strong
      >
      <label
        >{{ t("key_retype") }}<ElInput v-model="confirmName" autocomplete="off"
      /></label>
      <label
        >{{ t("dir_password")
        }}<ElInput v-model="password" type="password" autocomplete="off"
      /></label>
      <label v-if="preview.mode !== 'unload'"
        >{{ t(preview.mode === "load" ? "key_secret" : "key_new")
        }}<ElInput
          v-model="passphrase"
          type="password"
          autocomplete="new-password"
      /></label>
      <label v-if="['create', 'change'].includes(preview.mode)"
        >{{ t("key_repeat")
        }}<ElInput v-model="repeat" type="password" autocomplete="new-password"
      /></label>
      <ElButton @click="clear">{{ t("cancel") }}</ElButton>
      <ElButton
        type="primary"
        :disabled="
          confirmName !== name ||
          !password ||
          (preview.mode !== 'unload' && !passphrase) ||
          (['create', 'change'].includes(preview.mode) && repeat !== passphrase)
        "
        @click="run(preview.mode)"
        >{{ t("confirm") }}</ElButton
      >
    </template>
  </details>
</template>
<style scoped>
summary {
  cursor: pointer;
}
label {
  display: block;
  max-width: 32rem;
  margin-block: 0.8rem;
}
p,
strong {
  overflow-wrap: anywhere;
}
</style>
