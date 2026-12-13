<script setup lang="ts">
import { ref, onBeforeUnmount } from "vue";
import { ElButton, ElInput, ElDialog } from "element-plus";
import { useI18n } from "vue-i18n";
import { request } from "../../api";
import { message, write } from "../auth/session";
import type { paths } from "../../openapi";
type Route = paths["/api/zfs/snapshots/restore"]["post"];
type Body = Route["requestBody"]["content"]["application/json"];
type Report = Route["responses"][200]["content"]["application/json"]["data"];
const emit = defineEmits<{ refresh: [] }>();
const { t } = useI18n();
const visible = ref(false),
  busy = ref(false),
  failure = ref(""),
  source = ref(""),
  target = ref(""),
  confirmName = ref(""),
  password = ref("");
const action = ref<"clone" | "delete" | "rollback" | "review">("review");
const result = ref<Report>();
const key = "zfs.restore.review",
  receipt = ref("");
try {
  receipt.value = sessionStorage.getItem(key) ?? "";
} catch {
  failure.value = "sc_storage";
}
let active = true;
onBeforeUnmount(() => {
  active = false;
  password.value = "";
});
const additional = ref<string[]>([]),
  recursive = ref(false);
function open(
  kind: typeof action.value,
  name: string,
  more: string[] = [],
  tree = false,
) {
  additional.value = [...more];
  recursive.value = tree;
  action.value = kind;
  source.value = name;
  target.value = "";
  confirmName.value = "";
  password.value = "";
  failure.value = "";
  result.value = undefined;
  visible.value = true;
  if (kind === "review") void run();
}
defineExpose({ open });
const send = async (body: Body) => {
  const init = await write(body);
  if (!active) throw new Error();
  return request<Report>("zfs/snapshots/restore", init);
};
function matchesDeletion(r: Report) {
  const items = r.items;
  const more = r.additional ?? [];
  if (
    !items?.length ||
    (r.recursive ?? false) !== recursive.value ||
    !Array.isArray(more) ||
    more.length !== additional.value.length ||
    !more.every((name, i) => name === additional.value[i]) ||
    new Set(items.map((item) => item.name)).size !== items.length ||
    new Set(items.map((item) => item.id)).size !== items.length ||
    !items.every(
      (item) => item.id && Number.isSafeInteger(item.tx) && item.tx > 0,
    )
  )
    return false;
  if (!recursive.value)
    return (
      items.length === more.length + 1 &&
      more.every((name, i) => name === items[i + 1]?.name)
    );
  const [root, short] = source.value.split("@");
  return (
    !more.length &&
    items.slice(1).every(({ name, tx }) => {
      const [dataset, suffix, extra] = name.split("@");
      return (
        dataset?.startsWith(root + "/") &&
        dataset.split("/").every(Boolean) &&
        suffix === short &&
        extra === undefined &&
        tx === items[0]?.tx
      );
    })
  );
}
function unknownReport(prior: Report): Report {
  return {
    ...prior,
    code: "unknown",
    receipt: undefined,
    items:
      prior.action === "delete"
        ? prior.items?.map((item) => ({ ...item, state: "unknown" }))
        : prior.items,
  };
}
async function run() {
  if (busy.value) return;
  const prior = result.value,
    change = prior?.code === "preview";
  const body: Body = change
    ? {
        confirmed: true,
        receipt: prior.receipt,
        ...(action.value !== "clone"
          ? { password: password.value, confirmName: confirmName.value }
          : {}),
      }
    : action.value === "review"
      ? { review: true, receipt: receipt.value }
      : {
          action: action.value,
          source: source.value,
          target: target.value,
          ...(action.value === "delete"
            ? { additional: additional.value, recursive: recursive.value }
            : {}),
        };
  if (prior?.wake) body.wake = prior.wake;
  busy.value = true;
  failure.value = "";
  password.value = "";
  result.value = undefined;
  try {
    if (change) {
      if (!prior.receipt || !prior.items?.length) return;
      try {
        sessionStorage.setItem(key, prior.receipt);
        receipt.value = prior.receipt;
      } catch {
        failure.value = "sc_storage";
        return;
      }
    }
    const r = await send(body);
    if (!active) return;
    if (
      !r.code ||
      (r.code === "preview" &&
        (change ||
          action.value === "review" ||
          r.source !== source.value ||
          r.action !== action.value ||
          r.target !== target.value ||
          !r.receipt ||
          r.items?.[0]?.name !== source.value ||
          (action.value === "delete" && !matchesDeletion(r)))) ||
      (r.code === "wake" && !r.wake)
    )
      throw new Error();
    if (
      change &&
      action.value === "delete" &&
      r.code === "unknown" &&
      !r.items?.length
    ) {
      result.value = unknownReport(prior);
      return;
    }
    result.value = r;
    if (change && r.code === "ok") {
      receipt.value = "";
      sessionStorage.removeItem(key);
    }
  } catch (e) {
    failure.value = message(e);
    if (
      change &&
      prior &&
      ![
        "invalid_credentials",
        "rate_limited",
        "confirmation_required",
      ].includes(failure.value)
    )
      result.value = unknownReport(prior);
  } finally {
    busy.value = false;
  }
}
function close() {
  if (!visible.value) return;
  const code = result.value?.code;
  visible.value = false;
  password.value = "";
  result.value = undefined;
  if (code === "preview" || code === "wake")
    void send({ cancel: true }).catch(() => {
      if (active) emit("refresh");
    });
  if (code === "ok" || code === "unknown") emit("refresh");
}
function status(code: string) {
  return ["unknown", "ok", "matched", "blocked", "conflict"].includes(code)
    ? "rs_" + code
    : "sc_" + code;
}
</script>
<template>
  <ElButton v-if="receipt" @click="open('review', '')">{{
    t("reviewRestore")
  }}</ElButton>
  <ElDialog
    v-if="visible"
    :model-value="true"
    :title="t(action === 'review' ? 'reviewRestore' : action + 'Snapshot')"
    :show-close="!busy"
    :close-on-click-modal="false"
    :close-on-press-escape="!busy"
    @close="close"
  >
    <p>{{ source || result?.source }} {{ target || result?.target }}</p>
    <p v-if="action === 'delete' && !result?.items">
      {{ recursive ? t("sd_recursive") : additional.join(", ") }}
    </p>
    <p v-if="busy" role="status">{{ t("fetching") }}</p>
    <p v-if="failure" role="alert">{{ t(failure) }}</p>
    <template v-if="result">
      <p v-if="result.code !== 'preview'" role="status">
        {{ t(status(result.code)) }}
      </p>
      <template
        v-if="
          (result.action === 'rollback' || result.action === 'delete') &&
          result.items
        "
      >
        <p role="alert">
          {{
            t(
              result.action === "delete"
                ? action === "review"
                  ? "sd_review"
                  : result.code === "preview"
                    ? "sd_loss"
                    : "sd_results"
                : action === "review"
                  ? "rs_current"
                  : "rs_loss",
            )
          }}
        </p>
        <p v-if="result.action === 'rollback'">
          {{ t("rs_written") }} {{ result.written }}
        </p>
        <ul>
          <li v-for="(item, i) in result.items" :key="item.name">
            <strong v-if="action !== 'review' && result.code === 'preview'">{{
              t(i || result.action === "delete" ? "rs_delete" : "rs_keep")
            }}</strong>
            {{ item.name }} · {{ item.id }}
            <strong v-if="item.state">{{
              t(item.state === "unknown" ? "sd_unknown" : "rs_" + item.state)
            }}</strong>
            <template
              v-if="item.state !== 'missing' && item.state !== 'replaced'"
            >
              · {{ t("rs_item", item) }}
              <span v-if="item.unsafe">{{ t("sd_unsafe") }}</span><span
                v-if="item.replica"
                >{{ t("rs_replica") }}</span
              >
              <span v-if="item.deferred">{{ t("rs_deferred") }}</span>
            </template>
          </li>
        </ul>
        <template v-if="result.code === 'preview'">
          <label>{{ t("rs_type") }}<ElInput v-model="confirmName" /></label>
          <label
            >{{ t("password")
            }}<ElInput
              v-model="password"
              type="password"
              autocomplete="current-password"
          /></label>
        </template>
      </template>
    </template>
    <label v-else-if="!busy && action === 'clone'"
      >{{ t("rs_target") }}<ElInput v-model="target"
    /></label>
    <template #footer>
      <ElButton :disabled="busy" @click="close">{{ t("cancel") }}</ElButton>
      <ElButton
        v-if="
          !busy &&
          ((!result && action !== 'review') ||
            result?.code === 'preview' ||
            result?.code === 'wake')
        "
        type="primary"
        :disabled="
          (action === 'clone' && !target) ||
          (action !== 'clone' &&
            result?.code === 'preview' &&
            (confirmName !== source || !password))
        "
        @click="run"
        >{{
          t(result?.wake ? "sc_allow" : result ? "rs_apply" : "zvol_preview")
        }}</ElButton
      >
    </template>
  </ElDialog>
</template>
<style scoped>
label {
  display: block;
  margin-block: 1rem;
}
p,
li {
  overflow-wrap: anywhere;
}
</style>
