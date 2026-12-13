<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { ElButton, ElInput } from "element-plus";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/tasks/editor"]["post"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Scan = NonNullable<
  paths["/api/zfs/pools"]["get"]["responses"][200]["content"]["application/json"]["data"]["items"][number]["scan"]
>;
const props = defineProps<{ pool: string; scan: Scan; admin?: boolean }>();
const emit = defineEmits<{ refresh: [] }>();
const { t, locale } = useI18n();
const wake = ref<{ action: "inspectScrub" | "previewScrub"; rule: string }>();
const busy = ref(false),
  plan = ref<Result>(),
  pending = ref<Result>(),
  notice = ref(""),
  calendar = ref("*-*-01 03:00:00"),
  confirmName = ref(""),
  password = ref("");
const idle = computed(() =>
  ["NONE", "FINISHED", "CANCELED"].includes(props.scan.state),
);
const schedule = computed(() => !!pending.value?.draft.calendar);
function date(at?: number) {
  return at ? new Date(at).toLocaleString(locale.value) : t("unknown");
}
function cancel() {
  wake.value = undefined;
  pending.value = undefined;
  password.value = "";
  confirmName.value = "";
}
watch(
  () => [props.admin, props.scan.revision] as const,
  ([admin, rev], [old, prev]) => {
    if (admin !== old || rev !== prev) {
      cancel();
      plan.value = undefined;
    }
  },
);
async function submit(
  action: "inspectScrub" | "previewScrub" | "startScrub" | "scheduleScrub",
  rule = "",
) {
  if (busy.value || !props.admin) return;
  const revision = props.scan.revision;
  const confirmed = action === "startScrub" || action === "scheduleScrub";
  if (!confirmed && !wake.value) {
    wake.value = { action, rule };
    notice.value = "";
    return;
  }
  busy.value = true;
  notice.value = "";
  const body = {
    action,
    pool: props.pool,
    allowWake: true,
    confirmed,
    draft: {
      name: "",
      user: "",
      calendar: confirmed ? pending.value?.draft.calendar : rule,
      boot: 0,
      persistent: false,
      script: "",
      reference: "",
      revision: confirmed ? pending.value?.draft.revision : revision,
    },
    ...(action === "scheduleScrub"
      ? { confirmName: confirmName.value, password: password.value }
      : {}),
  };
  cancel();
  try {
    const out = await request<Result>("tasks/editor", await write(body));
    if (confirmed) {
      notice.value = action === "startScrub" ? "scrubAccepted" : "scrubSaved";
      plan.value = undefined;
      emit("refresh");
      return;
    }
    if (!props.admin || props.scan.revision !== revision || !out.scrub) {
      notice.value = "scrubConflict";
      return;
    }
    if (action === "inspectScrub") plan.value = out;
    else pending.value = out;
  } catch (e) {
    plan.value = undefined;
    notice.value =
      e instanceof ApiError && e.status === 409
        ? "scrubConflict"
        : e instanceof ApiError &&
            [
              "editor_unavailable",
              "editor_calendar",
              "editor_expired",
            ].includes(e.code)
          ? e.code
          : confirmed &&
              (!(e instanceof ApiError) || !e.status || e.status >= 500)
            ? "scrubUnknown"
            : message(e);
    if (confirmed) emit("refresh");
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <div class="scrub" :aria-busy="busy">
    <strong>{{ t("scrubTitle") }}</strong>
    <p v-if="scan.state === 'NONE'">{{ t("scrubNone") }}</p>
    <p v-else>
      {{ scan.kind }} · {{ t("scan_" + scan.state) }} ·
      {{ date((scan.started ?? 0) * 1000) }}
      <span v-if="scan.ended">– {{ date(scan.ended * 1000) }}</span> ·
      {{ t("scrubErrors") }} {{ scan.errors ?? t("unknown") }}
    </p>
    <p v-if="scan.total">
      {{ t("scrubExamined") }}
      {{ scan.examined?.toLocaleString(locale) ?? t("unknown") }} /
      {{ scan.total.toLocaleString(locale) }} B
    </p>
    <template v-if="admin && scan.revision">
      <div v-if="wake" class="actions">
        <p role="alert">{{ pool }} · {{ t("scrubWake") }}</p>
        <ElButton type="primary" @click="submit(wake.action, wake.rule)">{{
          t("scrubAllow")
        }}</ElButton>
        <ElButton @click="cancel">{{ t("cancel") }}</ElButton>
      </div>
      <ElButton
        v-else
        :disabled="busy || !!pending"
        @click="submit('inspectScrub')"
        >{{ t("scrubHistory") }}</ElButton
      >
      <template v-if="plan?.scrub">
        <p>
          {{ t("scrubNext") }} {{ date(plan.scrub.next) }}
          <span v-if="plan.scrub.managed"> · {{ plan.draft.name }}</span>
        </p>
        <p>
          {{ t("scrubLog") }}
          {{
            plan.scrub.history?.map((v) => date(Date.parse(v))).join(" · ") ||
            t("scrubNoHistory")
          }}
        </p>
      </template>
      <p v-if="(pending ?? plan)?.scrub?.external" role="alert">
        {{ t("scrubExternal") }}
      </p>
      <p v-if="(pending ?? plan)?.scrub?.blocked">{{ t("scrubBlocked") }}</p>
      <p v-if="(pending ?? plan)?.scrub?.managed">{{ t("scrubManaged") }}</p>
      <div v-if="idle && !pending && !wake" class="actions">
        <ElButton :disabled="busy" @click="submit('previewScrub')">{{
          t("scrubStart")
        }}</ElButton>
        <ElInput
          v-model="calendar"
          :aria-label="t('scrubRule')"
          :disabled="busy"
        />
        <ElButton
          :disabled="
            busy ||
            !calendar ||
            plan?.scrub?.external ||
            plan?.scrub?.managed ||
            plan?.scrub?.blocked
          "
          @click="submit('previewScrub', calendar)"
          >{{ t("scrubSchedule") }}</ElButton
        >
      </div>
      <div v-if="pending" class="actions">
        <p>{{ pool }} · {{ t("scrubRisk") }}</p>
        <template v-if="schedule">
          <p>
            {{ pending.draft.name }} · {{ pending.draft.calendar }} ·
            {{ pending.zone }} · {{ pending.times.join(" · ") }}
          </p>
          <template
            v-if="
              !pending.scrub?.external &&
              !pending.scrub?.blocked &&
              !pending.scrub?.managed
            "
            ><p>{{ t("scrubRoot") }}</p>
            <ElInput
              v-model="confirmName"
              :placeholder="pool"
              :aria-label="t('scrubPool')" />
            <ElInput
              v-model="password"
              type="password"
              autocomplete="current-password"
              :placeholder="t('password')"
              :aria-label="t('password')"
          /></template>
        </template>
        <ElButton
          type="primary"
          :disabled="
            busy ||
            (schedule &&
              (confirmName !== pool ||
                !password ||
                pending.scrub?.external ||
                pending.scrub?.managed ||
                pending.scrub?.blocked))
          "
          @click="submit(schedule ? 'scheduleScrub' : 'startScrub')"
          >{{ t("confirm") }}</ElButton
        >
        <ElButton @click="cancel">{{ t("cancel") }}</ElButton>
      </div>
      <p v-if="busy" role="status">{{ t("fetching") }}</p>
    </template>
    <p v-else>{{ t(admin ? "scrubReadonly" : "adminOnly") }}</p>
    <p v-if="notice" role="alert">{{ pool }} · {{ t(notice) }}</p>
  </div>
</template>
<style scoped>
.scrub {
  padding: 1rem 0;
  overflow-wrap: anywhere;
}
.actions {
  display: flex;
  gap: 0.75rem;
  flex-wrap: wrap;
  align-items: center;
  margin-top: 0.75rem;
}
.actions p {
  width: 100%;
  margin: 0;
}
.actions .el-input {
  max-width: 17rem;
}
.actions .el-button {
  margin: 0;
}
</style>
