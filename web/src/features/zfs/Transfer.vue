<script setup lang="ts">
import { ref, onBeforeUnmount } from "vue";
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import { request } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/zfs/transfer"]["post"];
type Body = Endpoint["requestBody"]["content"]["application/json"];
type Report = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Pool = NonNullable<Report["pools"]>[number];
const emit = defineEmits<{ refresh: [] }>();
const { t } = useI18n();
const busy = ref(false),
  notice = ref(""),
  pools = ref<Pool[]>([]),
  preview = ref<Body>();
const controller = new AbortController();
onBeforeUnmount(() => controller.abort());
function change(mode: Body["mode"], p: Pool) {
  return run({ mode, name: p.name, id: p.id, allowWake: true });
}
async function run(body: Body) {
  if (busy.value) return;
  busy.value = true;
  notice.value = "";
  preview.value = undefined;
  pools.value = [];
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
        r.pools[0]?.active !== (body.mode !== "export"))
    )
      throw new Error();
    pools.value = r.pools ?? [];
    if (r.code === "preview") {
      if (
        !r.ticket ||
        pools.value.length !== 1 ||
        pools.value[0]?.id !== body.id ||
        pools.value[0]?.name !== body.name
      )
        throw new Error();
      preview.value = { ...body, ticket: r.ticket, confirmed: true };
    }
    notice.value =
      r.code === "scanned" && !pools.value.length
        ? "transfer_empty"
        : "transfer_" + r.code;
  } catch (e) {
    notice.value = body.confirmed ? "transfer_unknown" : message(e);
  } finally {
    busy.value = false;
    if (body.confirmed && !signal.aborted) emit("refresh");
  }
}
</script>
<template>
  <details :aria-busy="busy">
    <summary>{{ t("transferPool") }}</summary>
    <p>{{ t("transferRisk") }}</p>
    <ElButton
      :disabled="busy"
      @click="run({ mode: 'scan', allowWake: true })"
      >{{ t("transferScan") }}</ElButton
    >
    <p v-if="busy" role="status">{{ t("fetching") }}</p>
    <p v-if="notice" role="alert">{{ t(notice) }}</p>
    <section v-for="p in pools" :key="p.id">
      <p>
        <strong>{{ p.name }}</strong> · {{ p.id }} ·
        {{ t(p.active ? "transferActive" : "transferCandidate") }} ·
        {{ p.members.join(", ") }}
      </p>
      <p v-if="p.active">
        {{ t("transferProps", { read: p.readonly, cache: p.cache }) }}
      </p>
      <p v-if="p.dependency" role="alert">
        {{ t("transfer_" + p.dependency) }}
      </p>
      <template v-if="preview">
        <ElButton
          @click="
            preview = undefined;
            notice = '';
            pools = [];
          "
          >{{ t("cancel") }}</ElButton
        >
        <ElButton type="primary" @click="run(preview)">{{
          t("transferConfirm", { mode: t("transfer_" + preview.mode) })
        }}</ElButton>
      </template>
      <template v-else-if="notice === 'transfer_scanned' && !p.dependency">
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
  </details>
</template>
