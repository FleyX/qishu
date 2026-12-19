<script setup lang="ts">
import "element-plus/theme-chalk/el-input.css";
import { poolDisks } from "../disks/poolDisks";
import { onBeforeUnmount, computed, ref, watch } from "vue";
import { ElButton, ElInput } from "element-plus";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
import { useCapacity } from "./capacity";
type Endpoint = paths["/api/zfs/replace"]["post"];
type Report = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Disks =
  paths["/api/disks"]["get"]["responses"][200]["content"]["application/json"]["data"];
type Pool =
  paths["/api/zfs/pools"]["get"]["responses"][200]["content"]["application/json"]["data"]["items"][number];
const controller = new AbortController();
const { signal } = controller;
onBeforeUnmount(() => controller.abort());
const props = defineProps<{ pool: Pool }>();
const emit = defineEmits<{ refresh: [] }>();
const { t } = useI18n(),
  capacity = useCapacity();
const busy = ref(false),
  disks = ref<Disks>(),
  position = ref(""),
  target = ref(""),
  password = ref(""),
  name = ref(""),
  report = ref<Report>(),
  notice = ref("");
const prompt = computed(() =>
  [props.pool.name, position.value, report.value?.member].join("/"),
);
const original = computed(() =>
  props.pool.nodes.find((node) => node.position === position.value),
);
const candidates = computed(() => poolDisks(disks.value?.items ?? []));
let generation = 0;
function cancel() {
  generation++;
  disks.value = report.value = undefined;
  name.value =
    target.value =
    password.value =
    position.value =
    notice.value =
      "";
}
watch(
  () => props.pool.scan?.revision,
  () => {
    if (disks.value || report.value?.code === "preview") {
      cancel();
      notice.value = "replace_poolChanged";
    }
  },
);
async function act(action: "open" | "preview" | "confirm" | "status") {
  if (busy.value) return;
  const id = generation;
  busy.value = true;
  notice.value = "";
  const confirmed = action === "confirm";
  try {
    if (action === "open") {
      const list = await request<Disks>("disks", { signal });
      if (id === generation) {
        if (
          list.mode !== "native" ||
          list.partial !== false ||
          !Array.isArray(list.items)
        ) {
          notice.value = "diskPartial";
          return;
        }
        disks.value = list;
        report.value = undefined;
      }
      return;
    }
    const status = action === "status";
    const pool = props.pool.name;
    const body: Endpoint["requestBody"]["content"]["application/json"] = status
      ? { status, change: { pool } }
      : {
          change: {
            pool,
            position: position.value,
            revision: props.pool.scan?.revision,
            target: target.value,
            confirmed,
            ...(confirmed
              ? {
                  ticket: report.value?.ticket,
                  member: report.value?.member,
                  poolId: report.value?.poolId,
                }
              : {}),
          },
          password: password.value,
          confirmName: name.value,
        };
    const result = await request<Report>("zfs/replace", {
      ...(await write(body, signal)),
      signal,
    });
    if (id !== generation) return;
    cancel();
    report.value = result;
    position.value = result.position ?? "";
    target.value = result.target ?? "";
    notice.value = "replace_" + result.code;
  } catch (e) {
    if (id !== generation) return;
    cancel();
    notice.value =
      confirmed && (!(e instanceof ApiError) || !e.status || e.status >= 500)
        ? "replace_unknown"
        : message(e);
  } finally {
    busy.value = false;
    if (confirmed || action === "status") emit("refresh");
  }
}
defineExpose({ busy });
</script>
<template>
  <section :aria-busy="busy">
    <template v-if="report?.code === 'preview'">
      <p>
        {{ pool.name }} · {{ report.health }} · {{ report.position }} · GUID
        {{ report.member }} · {{ original?.disk ?? t("poolUnlinked") }} ·
        {{ original?.state ?? t("unknown") }}
      </p>
      <p>
        {{ t("replaceTarget") }} {{ report.target }} ·
        {{ capacity(report.capacity) }} ≥ {{ capacity(report.minimum) }}
      </p>
      <p role="alert">{{ t("replaceRisk") }}</p>
      <label
        >{{ t("replaceType") }} <code>{{ prompt }}</code><ElInput
          v-model="name"
          :disabled="busy"
      /></label>
      <label
        >{{ t("password")
        }}<ElInput
          v-model="password"
          type="password"
          autocomplete="current-password"
          :disabled="busy"
      /></label>
      <ElButton
        type="danger"
        :disabled="busy || name !== prompt || !password"
        @click="act('confirm')"
        >{{ t("confirm") }}</ElButton
      >
    </template>
    <template v-else-if="disks">
      <label
        >{{ t("poolPosition") }}
        <select v-model="position" :disabled="busy">
          <option
            v-for="n in pool.nodes.filter(
              (n) => n.kind === 'disk' && n.position.startsWith('data.'),
            )"
            :key="n.position"
            :value="n.position"
          >
            {{ n.position }} · {{ n.disk ?? t("poolUnlinked") }} · {{ n.state }}
          </option>
        </select></label
      >
      <label
        >{{ t("replaceTarget") }}
        <select v-model="target" :disabled="busy">
          <option v-for="d in candidates" :key="d.name" :value="d.fingerprint">
            {{ d.name }} · {{ capacity(d.capacity) }} · {{ d.fingerprint }}
          </option>
        </select></label
      >
      <p v-if="disks.partial || !candidates?.length">
        {{ t("replace_blocked") }}
      </p>
      <p>{{ t("replaceWake") }}</p>
      <ElButton
        :disabled="busy || disks.partial || !position || !target"
        @click="act('preview')"
        >{{ t("replaceCheck") }}</ElButton
      >
    </template>
    <template v-else>
      <ElButton
        :disabled="
          busy ||
          !pool.scan?.revision ||
          !['NONE', 'FINISHED', 'CANCELED'].includes(pool.scan.state)
        "
        @click="act('open')"
        >{{ t("replaceDisk") }}</ElButton
      >
      <ElButton :disabled="busy" @click="act('status')">{{
        t("replaceStatus")
      }}</ElButton>
      <p v-if="report?.member">
        {{ pool.name }} · {{ report.health ?? t("unknown") }} ·
        {{ report.position }} · GUID {{ report.member }} → {{ report.target }}
      </p>
    </template>
    <ElButton
      v-if="disks || report?.code === 'preview'"
      :disabled="busy"
      @click="cancel"
      >{{ t("cancel") }}</ElButton
    >
    <p v-if="busy" role="status">{{ t("fetching") }}</p>
    <p v-else-if="notice" role="alert">{{ t(notice) }}</p>
  </section>
</template>
<style scoped>
section {
  overflow-wrap: anywhere;
  margin-block: 1rem;
}
label {
  display: block;
  margin-bottom: 0.75rem;
}
select {
  max-width: 100%;
  padding: 0.5rem;
  color: var(--el-text-color-primary);
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color);
}
.el-input {
  max-width: 25rem;
  display: flex;
}
</style>
