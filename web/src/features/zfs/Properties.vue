<script setup lang="ts">
import { onBeforeUnmount, computed, ref, nextTick } from "vue";
import { ElButton, ElInput } from "element-plus";
import "element-plus/theme-chalk/el-input.css";
import { useI18n } from "vue-i18n";
import { useQueryClient } from "@tanstack/vue-query";
import { ApiError, request } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/zfs/properties"]["post"];
type Change = Endpoint["requestBody"]["content"]["application/json"];
type Report = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Impact = NonNullable<Report["changes"]>[number];
const controller = new AbortController();
const { signal } = controller;
onBeforeUnmount(() => controller.abort());
const props = defineProps<{ name?: string; parents: string[] }>();
const { t, te } = useI18n();
const client = useQueryClient();
const action = props.name ? "edit" : "create",
  parent = ref(""),
  target = computed(() => props.name || parent.value),
  child = ref(""),
  values = ref<Record<string, string>>({});
const busy = ref(false),
  notice = ref(""),
  report = ref<Report>(),
  pending = ref<Change>(),
  heading = ref<HTMLElement>();
const choices: Record<string, string[]> = {
  quota: [],
  reservation: [],
  compression: ["off", "lz4", "gzip", "zstd"],
  mountpoint: [],
  recordsize: [
    "512",
    "1024",
    "2048",
    "4096",
    "8192",
    "16384",
    "32768",
    "65536",
    "131072",
  ],
  atime: ["on", "off"],
  readonly: ["on", "off"],
  sync: ["standard", "always", "disabled"],
};
function reset() {
  child.value = "";
  values.value = Object.fromEntries(Object.keys(choices).map((k) => [k, ""]));
  notice.value = "";
  report.value = undefined;
  pending.value = undefined;
}
reset();
defineExpose({ busy });
function preview() {
  if (!target.value) return;
  const edits = Object.fromEntries(
    Object.entries(values.value).filter(([, v]) => v),
  );
  const name = target.value + (action === "create" ? "/" + child.value : "");
  if (
    (action === "create" && (!child.value || child.value.includes("/"))) ||
    (action === "edit" && !Object.keys(edits).length) ||
    (Object.values(edits).includes("inherit") && Object.keys(edits).length > 1)
  ) {
    notice.value = "dsInput";
    return;
  }
  void run({ name, action, values: edits });
}
async function run(q: Change) {
  if (busy.value) return;
  busy.value = true;
  pending.value = undefined;
  notice.value = "";
  report.value = undefined;
  try {
    const r = await request<Report>("zfs/properties", {
      ...(await write(q, signal)),
      signal,
    });
    if (
      !q.confirmed &&
      r.code === "preview" &&
      r.version &&
      r.changes?.length
    ) {
      pending.value = { ...q, confirmed: true, version: r.version };
      report.value = r;
    } else if (
      q.confirmed &&
      ["ok", "partial", "unknown", "failed"].includes(r.code)
    ) {
      report.value = r;
      notice.value = "dataset_" + r.code;
    } else notice.value = "dataset_unknown";
  } catch (e) {
    notice.value =
      e instanceof ApiError && e.code.startsWith("dataset_") && te(e.code)
        ? e.code
        : q.confirmed &&
            (!(e instanceof ApiError) || !e.status || e.status >= 500)
          ? "dataset_unknown"
          : message(e);
  } finally {
    busy.value = false;
    if (q.confirmed && !signal.aborted)
      void client.invalidateQueries({ queryKey: ["zfs/datasets"] });
    await nextTick();
    heading.value?.focus();
  }
}
function describe(p: Impact["after"]) {
  return p.value + " · " + t("dsOrigin." + p.source, { name: p.from });
}
</script>
<template>
  <div class="editor" :aria-busy="busy">
    <h4 ref="heading" tabindex="-1">
      {{ t("dataset_" + action) }} · {{ target
      }}{{ action === "create" ? "/" + child : "" }}
    </h4>
    <p v-if="notice" role="status">{{ t(notice) }}</p>
    <form v-if="!report" @submit.prevent="preview">
      <p>{{ t("dsInput") }}</p>
      <fieldset :disabled="busy">
        <label v-if="!name"
          >{{ t("dsParent")
          }}<select v-model="parent" required>
            <option disabled value="">—</option>
            <option v-for="p in parents" :key="p">{{ p }}</option>
          </select></label
        >
        <label v-if="action === 'create'"
          >{{ t("dsChild")
          }}<ElInput v-model="child" :aria-label="t('dsChild')"
        /></label>
        <label v-for="(options, k) in choices" :key="k"
          >{{ k }}
          <select v-if="options.length" v-model="values[k]" :aria-label="k">
            <option value="">{{ t("dsKeep") }}</option>
            <option v-if="action === 'edit'" value="inherit">
              {{ t("dsInherit") }}
            </option>
            <option v-for="o in options" :key="o" :value="o">{{ o }}</option>
          </select>
          <ElInput
            v-else
            v-model="values[k]"
            :aria-label="k"
            :placeholder="k === 'mountpoint' ? t('dsPath') : t('dsAmount')"
          />
        </label>
      </fieldset>
      <ElButton type="primary" native-type="submit" :loading="busy">{{
        t("dsPreview")
      }}</ElButton>
    </form>
    <template v-else>
      <p v-if="report.risk" role="alert">{{ t("dsRisk") }}</p>
      <p>{{ t("dsMount") }}</p>
      <ul>
        <li v-for="i in report.changes" :key="i.name + '@' + i.after.name">
          <strong>{{ i.name }} · {{ i.after.name }}</strong>
          {{ i.before ? describe(i.before) : "—" }} → {{ describe(i.after) }}
          <span v-if="!pending">
            · {{ t("dsActual") }}
            {{ i.actual ? describe(i.actual) : t("unknown") }} ·
            {{ t(i.matched ? "dsMatch" : "dsVerify") }}</span
          >
        </li>
      </ul>
      <ElButton
        v-if="pending"
        type="primary"
        :disabled="busy"
        @click="run(pending)"
        >{{ t("confirm") }}</ElButton
      >
    </template>
    <ElButton v-if="pending" :disabled="busy" @click="reset">{{
      t("cancel")
    }}</ElButton>
  </div>
</template>
<style scoped>
.editor {
  padding: 12px;
  overflow-wrap: anywhere;
}
fieldset {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(215px, 1fr));
  gap: 12px;
  border: 0;
  padding: 0;
  margin-bottom: 16px;
}
label {
  display: grid;
  gap: 4px;
}
select {
  color: var(--el-text-color-primary);
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color);
  border-radius: 4px;
  height: 32px;
}
ul {
  max-height: 30vh;
  overflow: auto;
  line-height: 1.8;
}
[role="alert"] {
  color: var(--el-color-danger);
}
form {
  margin-bottom: 8px;
}
</style>
