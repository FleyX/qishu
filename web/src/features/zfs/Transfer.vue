<script setup lang="ts">
import { ref, onBeforeUnmount } from "vue";
import { ElButton, ElInput } from "element-plus";
import { useI18n } from "vue-i18n";
import { request } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/zfs/transfer"]["post"];
type Body = Endpoint["requestBody"]["content"]["application/json"];
type Report = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Pool = NonNullable<Report["pools"]>[number];
const props = defineProps<{ target?: string }>();
const emit = defineEmits<{ refresh: [] }>();
const { t } = useI18n();
const password = ref(""),
  confirmName = ref(""),
  scope = ref<Report["scope"]>();
function reset() {
  password.value = confirmName.value = notice.value = "";
  preview.value = scope.value = undefined;
  pools.value = [];
}
const busy = ref(false),
  notice = ref(""),
  pools = ref<Pool[]>([]),
  preview = ref<Body>();
const controller = new AbortController();
onBeforeUnmount(() => controller.abort());
function change(mode: Body["mode"], p: Pool) {
  return run({ mode, name: p.name, id: p.id });
}
async function run(body: Body) {
  if (busy.value) return;
  busy.value = true;
  reset();
  const signal = controller.signal;
  try {
    const r = await request<Report>("zfs/transfer", {
      ...(await write(body, signal)),
      signal,
    });
    if (signal.aborted) return;
    if (
      !r ||
      !(
        body.confirmed
          ? [
              "complete",
              "unknown",
              "changed",
              "blocked",
              "shared",
              "tasks",
              "busy",
              "mounted",
              "unavailable",
            ]
          : body.mode === "scan"
            ? ["scanned", "unavailable", "unknown"]
            : [
                "preview",
                "changed",
                "unknown",
                "blocked",
                "shared",
                "tasks",
                "busy",
                "mounted",
                "unavailable",
              ]
      ).includes(r.code)
    )
      throw new Error();
    if (
      r.pools !== undefined &&
      (!Array.isArray(r.pools) ||
        r.pools.some(
          (p) =>
            !p.id ||
            !p.name ||
            typeof p.active !== "boolean" ||
            !Array.isArray(p.members),
        ))
    )
      throw new Error();
    if (
      r.code === "complete" &&
      (r.pools?.length !== 1 ||
        r.pools[0]?.id !== body.id ||
        r.pools[0]?.name !== body.name ||
        r.pools[0]?.active !==
          (body.mode !== "export" && body.mode !== "destroy"))
    )
      throw new Error();
    pools.value = r.pools ?? [];
    if (r.code === "scanned") {
      pools.value = pools.value.filter((p) =>
        props.target ? p.active && p.name === props.target : !p.active,
      );
      if (props.target && pools.value.length !== 1) {
        pools.value = [];
        notice.value = "transfer_changed";
        return;
      }
    }
    if (r.code === "preview") {
      if (
        !r.ticket ||
        pools.value.length !== 1 ||
        pools.value[0]?.id !== body.id ||
        pools.value[0]?.name !== body.name
      )
        throw new Error();
      if (body.mode === "destroy") {
        const p = pools.value[0],
          s = r.scope;
        if (
          !p?.active ||
          p.readonly !== "off" ||
          p.dependency ||
          !p.members.length ||
          !s ||
          !/^\d+$/.test(s.size) ||
          !/^\d+$/.test(s.allocated) ||
          !Array.isArray(s.datasets) ||
          !s.datasets.includes(p.name) ||
          !Array.isArray(s.snapshots)
        )
          throw new Error();
        scope.value = s;
      }
      preview.value = { ...body, ticket: r.ticket, confirmed: true };
    }
    if (body.mode === "destroy" && r.code === "complete") {
      notice.value = "destroyComplete";
      return;
    }
    notice.value =
      r.code === "scanned" && !pools.value.length
        ? "transfer_empty"
        : "transfer_" + r.code;
  } catch (e) {
    reset();
    const key = message(e);
    notice.value =
      body.confirmed &&
      ![
        "invalid_credentials",
        "confirmation_required",
        "rate_limited",
      ].includes(key)
        ? "transfer_unknown"
        : key;
  } finally {
    busy.value = false;
    // 断线后刷新失败会卸载本组件，需保留未知提示和只读核对入口。
    if (
      body.confirmed &&
      !signal.aborted &&
      (body.mode !== "destroy" || notice.value === "destroyComplete")
    )
      emit("refresh");
  }
}
defineExpose({ busy });
</script>
<template>
  <section :aria-busy="busy">
    <p>{{ t("transferRisk") }}</p>
    <ElButton :disabled="busy" @click="run({ mode: 'scan' })">{{
      t("transferScan")
    }}</ElButton>
    <p v-if="busy" role="status">{{ t("fetching") }}</p>
    <p v-if="notice" role="alert">{{ t(notice) }}</p>
    <section v-for="p in pools" :key="p.id">
      <p>
        <strong>{{ p.name }}</strong> · {{ p.id }} ·
        {{
          t(
            notice === "destroyComplete"
              ? "destroyedPool"
              : p.active
                ? "transferActive"
                : "transferCandidate",
          )
        }}
        ·
        {{ p.members.join(", ") }}
      </p>
      <p v-if="p.active">
        {{ t("transferProps", { read: p.readonly, cache: p.cache }) }}
      </p>
      <p v-if="p.dependency" role="alert">
        {{ t("transfer_" + p.dependency) }}
      </p>
      <template v-if="preview">
        <template v-if="scope">
          <p role="alert">{{ t("destroyWarning") }}</p>
          <p>{{ t("destroyCapacity", scope) }}</p>
          <p>{{ t("destroyDatasets") }} ({{ scope.datasets.length }})</p>
          <ul>
            <li v-for="name in scope.datasets" :key="name">{{ name }}</li>
          </ul>
          <p>{{ t("destroySnapshots") }} ({{ scope.snapshots.length }})</p>
          <ul>
            <li v-for="name in scope.snapshots" :key="name">{{ name }}</li>
          </ul>
          <label
            >{{ t("destroyName")
            }}<ElInput v-model="confirmName" autocomplete="off"
          /></label>
          <label
            >{{ t("password")
            }}<ElInput
              v-model="password"
              type="password"
              autocomplete="current-password"
          /></label>
        </template>
        <ElButton @click="reset">{{ t("cancel") }}</ElButton>
        <ElButton
          v-if="scope"
          type="danger"
          :disabled="confirmName !== p.name || !password"
          @click="run({ ...preview, password, confirmName })"
          >{{ t("destroyConfirm") }}</ElButton
        >
        <ElButton v-else type="primary" @click="run(preview)">{{
          t("transferConfirm", { mode: t("transfer_" + preview.mode) })
        }}</ElButton>
      </template>
      <template v-else-if="notice === 'transfer_scanned' && !p.dependency">
        <ElButton
          v-if="p.active && p.readonly === 'off'"
          type="danger"
          plain
          @click="change('destroy', p)"
          >{{ t("transfer_destroy") }}</ElButton
        >
        <ElButton v-if="p.active" @click="change('export', p)">{{
          t("transfer_export")
        }}</ElButton>
        <template v-else
          ><ElButton
            v-for="m in ['normal', 'readonly', 'temporary'] as const"
            :key="m"
            @click="change(m, p)"
            >{{ t("transfer_" + m) }}</ElButton
          ></template
        >
      </template>
    </section>
  </section>
</template>
