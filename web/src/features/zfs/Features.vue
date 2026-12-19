<script setup lang="ts">
import { ref, onBeforeUnmount } from "vue";
import { ElButton, ElInput } from "element-plus";
import "element-plus/theme-chalk/el-input.css";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/zfs/transfer"]["post"];
type Body = Endpoint["requestBody"]["content"]["application/json"];
type Report = Endpoint["responses"][200]["content"]["application/json"]["data"];
const emit = defineEmits<{ refresh: [] }>();
const props = defineProps<{ name: string }>();
const { t } = useI18n();
const controller = new AbortController();
const busy = ref(false),
  notice = ref(""),
  report = ref<Report>(),
  password = ref(""),
  confirmName = ref("");
const states = ["active", "enabled", "disabled", "unsupported"] as const;
function clear() {
  report.value = undefined;
  password.value = confirmName.value = notice.value = "";
}
onBeforeUnmount(() => {
  controller.abort();
  clear();
});
async function run(mode: "features" | "upgrade", confirmed = false) {
  if (busy.value) return;
  const previous = report.value;
  const body: Body = { mode, name: props.name };
  if (mode === "upgrade") {
    if (!previous?.features?.eligible || !!previous.ticket !== confirmed)
      return;
    body.id = previous.features.id;
    if (confirmed) {
      if (confirmName.value !== props.name || !password.value) return;
      Object.assign(body, {
        confirmed,
        ticket: previous.ticket,
        password: password.value,
        confirmName: confirmName.value,
      });
    }
  }
  busy.value = true;
  clear();
  const signal = controller.signal;
  try {
    const r = await request<Report>("zfs/transfer", {
      ...(await write(body, signal)),
      signal,
    });
    if (signal.aborted) return;
    if (
      [
        "unknown",
        "changed",
        "blocked",
        "shared",
        "tasks",
        "busy",
        "mounted",
        "unavailable",
      ].includes(r.code)
    ) {
      notice.value =
        r.code === "unknown" ? "featuresUnknown" : "transfer_" + r.code;
      return;
    }
    const f = r.features;
    const expected = confirmed
      ? "complete"
      : mode === "features"
        ? "scanned"
        : "preview";
    if (
      r.code !== expected ||
      !f?.id ||
      !f.compatibility ||
      !f.states ||
      typeof f.eligible !== "boolean" ||
      !Object.keys(f.states).length ||
      Object.values(f.states).some((v) => !states.includes(v)) ||
      (body.id && body.id !== f.id) ||
      !!r.ticket !== (expected === "preview") ||
      (expected === "preview" &&
        (!f.eligible ||
          !r.pools?.[0]?.active ||
          !Array.isArray(r.pools[0].members) ||
          !r.pools[0].members.length ||
          r.pools?.length !== 1 ||
          r.pools[0].id !== f.id ||
          r.pools[0].name !== props.name)) ||
      (confirmed &&
        (f.eligible ||
          f.compatibility !== "off" ||
          Object.keys(f.states).length !==
            Object.keys(previous!.features!.states).length ||
          Object.entries(previous!.features!.states).some(
            ([k, v]) =>
              !Object.hasOwn(f.states, k) ||
              (v === "active" && f.states[k] !== "active"),
          ) ||
          Object.values(f.states).some(
            (v) => v === "disabled" || v === "unsupported",
          )))
    )
      throw new Error();
    report.value = r;
    if (confirmed) {
      notice.value = "transfer_complete";
      emit("refresh");
    }
  } catch (e) {
    notice.value =
      confirmed &&
      !(
        e instanceof ApiError &&
        (e.code === "invalid_credentials" ||
          e.status === 429 ||
          e.status === 400)
      )
        ? "featuresUnknown"
        : message(e);
  } finally {
    busy.value = false;
  }
}
defineExpose({ busy });
</script>
<template>
  <section :aria-busy="busy">
    <ElButton :disabled="busy" @click="run('features')">{{
      t("inspectFeatures")
    }}</ElButton>
    <p role="status" v-if="busy">{{ t("fetching") }}</p>
    <p role="alert" v-if="notice">{{ t(notice) }}</p>
    <template v-if="report?.features">
      <p>
        {{ name }} · {{ report.features.id }} · {{ t("compatibility") }} ·
        {{ report.features.compatibility }}
      </p>
      <dl>
        <template v-for="state in states" :key="state">
          <dt>{{ t("feature_" + state) }}</dt>
          <dd>
            {{
              Object.keys(report.features.states)
                .filter((k) => report?.features?.states[k] === state)
                .sort()
                .join(", ") || t("featureNone")
            }}
          </dd>
        </template>
      </dl>
      <template v-if="report.features.eligible">
        <p role="alert">{{ t("featureRisk") }}</p>
        <template v-if="report.ticket">
          <p>{{ report.pools?.[0].members.join(", ") }}</p>
          <p>{{ t("transfer_preview") }}</p>
          <label
            >{{ t("poolConfirmName", { name })
            }}<ElInput v-model="confirmName" autocomplete="off"
          /></label>
          <label
            >{{ t("password")
            }}<ElInput
              v-model="password"
              type="password"
              autocomplete="current-password"
          /></label>
          <ElButton @click="clear">{{ t("cancel") }}</ElButton>
          <ElButton
            type="danger"
            :disabled="confirmName !== name || !password"
            @click="run('upgrade', true)"
            >{{ t("upgradePool") }}</ElButton
          >
        </template>
        <ElButton v-else @click="run('upgrade')">{{
          t("previewUpgrade")
        }}</ElButton>
      </template>
      <p v-else>{{ t("featureLimit") }}</p>
    </template>
  </section>
</template>
<style scoped>
section {
  margin-block: 1rem;
  overflow-wrap: anywhere;
}
label {
  display: block;
  max-width: 28rem;
  margin-bottom: 12px;
}
dt {
  font-weight: 600;
}
dd {
  margin: 4px 0 12px;
}
</style>
