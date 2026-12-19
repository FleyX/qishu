<script setup lang="ts">
import { ref, computed, watch } from "vue";
import { useI18n } from "vue-i18n";
import { ElInput, ElButton, ElCheckbox } from "element-plus";
import "element-plus/theme-chalk/el-input.css";
import "element-plus/theme-chalk/el-checkbox.css";
import { request } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/directories"]["post"];
type Query = Endpoint["requestBody"]["content"]["application/json"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
const emit = defineEmits<{ changed: []; denied: [reason: string] }>();
const props = defineProps<{ admin: boolean }>();
const { t } = useI18n();
const path = ref(""),
  user = ref(""),
  group = ref(""),
  action = ref<"adjust" | "replace" | "create">("adjust");
const scope = ref<NonNullable<Query["scope"]> | "current">("current");
const confirm = ref(""),
  password = ref(""),
  snapshot = ref(false);
const recursive = computed(
  () => scope.value !== "current" && action.value !== "create",
);
const files = computed(() => recursive.value && scope.value !== "directories");
const masks = ref(["0000", "0000", "0000", "0000"]);
const indexes = computed(() => {
  const ids = action.value === "adjust" ? [0, 1] : [0];
  return [
    ...(recursive.value && scope.value === "files" ? [] : ids),
    ...(files.value ? ids.map((i) => i + 2) : []),
  ];
});
function label(i: number) {
  return (
    (recursive.value ? t(i >= 2 ? "dir_files" : "dir_dirs") + " · " : "") +
    t(
      action.value === "adjust"
        ? i % 2
          ? "dir_remove"
          : "dir_add"
        : "dir_mode",
    )
  );
}
const result = ref<Result>(),
  busy = ref(false),
  error = ref("");
defineExpose({ busy });
const preview = computed(() => result.value?.code === "preview");
const locked = computed(() => busy.value || preview.value);
const readOnly = computed(() =>
  ["acl", "unverified"].includes(result.value?.code ?? ""),
);
const valid = computed(
  () =>
    path.value !== "" &&
    indexes.value.every((i) =>
      (i < 2 ? /^[02]?[0-7]{3}$/ : /^0?[0-7]{3}$/).test(masks.value[i]!),
    ) &&
    (!recursive.value ||
      !preview.value ||
      (confirm.value === path.value && password.value !== "")) &&
    (action.value !== "create" || (user.value && group.value)),
);
const labels = ["owner", "group", "other"];
const rights = ["read", "write", "execute"];
function toggle(i: number, b: number) {
  const n = Number.parseInt(masks.value[i]!, 8) || 0;
  masks.value[i] = ((n ^ b) & 0o2777).toString(8).padStart(4, "0");
}
function clear() {
  confirm.value = "";
  password.value = "";
  result.value = undefined;
  error.value = "";
}
watch([path, () => props.admin], () => {
  clear();
  user.value = "";
  group.value = "";
  scope.value = "current";
  snapshot.value = false;
  masks.value = ["0000", "0000", "0000", "0000"];
});
watch([action, scope], () => {
  snapshot.value = false;
  clear();
  masks.value = [
    action.value === "create" ? "0750" : "0000",
    "0000",
    "0000",
    "0000",
  ];
});
async function run(inspect = false) {
  if (!props.admin || busy.value || !path.value) return;
  const q: Query = {
    path: path.value,
    action: inspect ? "inspect" : action.value,
  };
  const commit = !inspect && preview.value;
  if (!inspect) {
    if (!valid.value || readOnly.value) return;
    Object.assign(q, {
      user: user.value,
      group: group.value,
      mode: masks.value[0],
      remove: action.value === "adjust" ? masks.value[1] : undefined,
    });
    if (recursive.value) {
      Object.assign(q, { scope: scope.value, snapshot: snapshot.value });
      if (files.value)
        Object.assign(q, {
          fileMode: masks.value[2],
          fileRemove: action.value === "adjust" ? masks.value[3] : undefined,
        });
      if (commit)
        Object.assign(q, { confirm: confirm.value, password: password.value });
    }
    if (commit)
      Object.assign(q, { ticket: result.value?.ticket, confirmed: true });
  }
  busy.value = true;
  clear();
  try {
    const r = await request<Result>("directories", await write(q));
    if (!props.admin) return;
    result.value = r;
    if (commit) emit("changed");
    if (inspect && r.current && action.value === "replace")
      masks.value[0] = (parseInt(r.current.mode, 8) & 0o2777)
        .toString(8)
        .padStart(4, "0");
  } catch (e) {
    error.value =
      commit && ["offline", "invalid_response"].includes(message(e))
        ? "dir_unknown"
        : message(e);
    if (["unauthorized", "forbidden"].includes(error.value))
      emit("denied", error.value);
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <section class="directory">
    <p v-if="!admin" role="alert">{{ t("forbidden") }}</p>
    <form v-else @submit.prevent="run()">
      <p>{{ t("dir_help") }}</p>
      <label
        >{{ t("dir_path")
        }}<ElInput v-model="path" :disabled="locked" placeholder="/srv/data"
      /></label>
      <div class="row">
        <ElButton :disabled="locked || !path" @click="run(true)">{{
          t("directory_inspect")
        }}</ElButton>
        <label
          v-for="kind in ['adjust', 'replace', 'create'] as const"
          :key="kind"
          ><input
            type="radio"
            name="action"
            v-model="action"
            :disabled="locked"
            :value="kind"
          />{{ t("directory_" + kind) }}</label
        >
      </div>
      <p v-if="!path">{{ t("dir_empty") }}</p>
      <template v-if="path">
        <div class="row" v-if="action !== 'create'">
          <label
            v-for="kind in ['current', 'directories', 'files', 'all'] as const"
            :key="kind"
            ><input
              type="radio"
              name="scope"
              v-model="scope"
              :disabled="locked"
              :value="kind"
            />{{ t("scope_" + kind) }}</label
          >
          <ElCheckbox v-if="recursive" v-model="snapshot" :disabled="locked">{{
            t("dir_snapshot")
          }}</ElCheckbox>
        </div>
        <div class="row">
          <label
            >{{ t("dir_owner")
            }}<ElInput
              v-model="user"
              :disabled="locked || readOnly"
              :placeholder="
                t(action === 'create' ? 'dir_required' : 'dir_keep')
              "
          /></label>
          <label
            >{{ t("dir_group")
            }}<ElInput
              v-model="group"
              :disabled="locked || readOnly"
              :placeholder="
                t(action === 'create' ? 'dir_required' : 'dir_keep')
              "
          /></label>
        </div>
        <div class="row">
          <fieldset v-for="i in indexes" :key="i">
            <legend>{{ label(i) }}</legend>
            <ElInput
              v-model="masks[i]"
              :aria-label="label(i)"
              maxlength="4"
              :disabled="locked || readOnly"
            />
            <div v-for="(who, j) in labels" :key="who" class="rights">
              <span>{{ t("dir_" + who) }}</span>
              <ElCheckbox
                v-for="(right, k) in rights"
                :key="right"
                :disabled="locked || readOnly"
                :model-value="
                  Boolean(parseInt(masks[i]!, 8) & (256 >> (3 * j + k)))
                "
                @change="toggle(i, 256 >> (3 * j + k))"
                >{{ t("dir_" + right) }}</ElCheckbox
              >
            </div>
            <ElCheckbox
              v-if="i < 2"
              :disabled="locked || readOnly"
              :model-value="Boolean(parseInt(masks[i]!, 8) & 1024)"
              @change="toggle(i, 1024)"
              >{{ t("dir_setgid") }}</ElCheckbox
            >
          </fieldset>
        </div>
      </template>
      <p v-if="error" role="alert">{{ t(error) }}</p>
      <div role="status">
        <p v-if="busy">{{ t("dir_busy") }}</p>
        <template v-if="result">
          <p>{{ path }} · {{ result.source }}</p>
          <p v-for="k in ['current', 'next'] as const" :key="k">
            <template v-if="result[k]"
              >{{ t("dir_" + k) }} · UID {{ result[k].uid }} · GID
              {{ result[k].gid }} · {{ result[k].mode }}</template
            >
          </p>
          <template v-if="result.summary">
            <p v-if="preview">
              {{ t(result.summary.root ? "dir_root" : "dir_noRoot") }} ·
              {{ t("dir_counts", result.summary) }}
            </p>
            <p v-else-if="result.code !== 'queued'">
              {{ t("dir_progress", result.summary) }}
            </p>
            <span v-for="(count, key) in result.summary.reasons" :key="key"
              >{{ t("skip_" + key) }} × {{ count }}　</span
            >
            <p v-if="result.summary.snapshot">{{ result.summary.snapshot }}</p>
          </template>
          <template v-if="preview && recursive">
            <p>{{ t("dir_risk") }}</p>
            <label>{{ t("dir_confirm") }}<ElInput v-model="confirm" /></label>
            <label
              >{{ t("dir_password")
              }}<ElInput
                v-model="password"
                type="password"
                autocomplete="current-password"
            /></label>
          </template>
          <p v-else>
            {{
              t(
                result.summary?.stop === "snapshot"
                  ? "dir_snapshotFailed"
                  : "dir_" + result.code,
              )
            }}
          </p>
          <p
            v-if="
              recursive &&
              !preview &&
              (result.operation ||
                result.summary?.stop ||
                ['partial', 'unknown'].includes(result.code))
            "
          >
            {{ t("dir_recovery") }}
          </p>
          <a v-if="result.operation" href="/operations"
            >{{ t("operations") }} · {{ result.operation }}</a
          >
        </template>
      </div>
      <ElButton
        native-type="submit"
        type="primary"
        :loading="busy"
        :disabled="!valid || readOnly || busy"
        >{{ t(preview ? "confirm" : "li_preview") }}</ElButton
      >
      <ElButton v-if="preview" @click="clear">{{ t("cancel") }}</ElButton>
    </form>
  </section>
</template>
<style scoped>
.directory {
  max-width: 850px;
  overflow-wrap: anywhere;
}
.row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 16px;
  margin: 16px 0;
}
fieldset {
  border: 1px solid var(--el-border-color);
  border-radius: var(--el-border-radius-base);
  flex: 1;
}
.rights {
  display: grid;
  align-items: center;
  grid-template-columns: repeat(4, 1fr);
}
.rights :deep(.el-checkbox) {
  margin-right: 8px;
}
</style>
