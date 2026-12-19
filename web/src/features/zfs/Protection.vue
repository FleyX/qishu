<script setup lang="ts">
import { useQuery } from "@tanstack/vue-query";
import { ref, watch } from "vue";
import { write } from "../auth/session";
import "element-plus/theme-chalk/el-dialog.css";
import "element-plus/theme-chalk/el-checkbox.css";
import "element-plus/theme-chalk/el-input-number.css";
import "element-plus/theme-chalk/el-input.css";
import { ElButton, ElDialog, ElCheckbox, ElInputNumber } from "element-plus";
import { useI18n } from "vue-i18n";
import { ApiError, request } from "../../api";
import { protectionMessages } from "./protectionMessages";
import ResourceList from "../../components/ResourceList.vue";
import type { paths } from "../../openapi";
import ProtectionPlans from "./ProtectionPlans.vue";
type Overview =
  paths["/api/protection"]["get"]["responses"][200]["content"]["application/json"]["data"];
type Change =
  paths["/api/protection"]["post"]["requestBody"]["content"]["application/json"];
const { t: label } = useI18n({ messages: protectionMessages });
const props = defineProps<{ admin?: boolean }>();
const draft = ref<Change>(),
  busy = ref(false),
  notice = ref("");
const kinds = ["snapshot", "offsite", "drill"];
function edit(row: Overview["rows"][number]) {
  notice.value = "";
  draft.value = {
    dataset: row.dataset,
    identity: row.identity,
    ...row.goal,
    hours: [...row.goal.hours],
  };
}
async function save() {
  const change = draft.value;
  if (!props.admin || busy.value || !change) return;
  busy.value = true;
  try {
    const init = await write(change);
    if (!props.admin || draft.value !== change) return;
    const result = await request<{ status: string }>("protection", init);
    if (result.status !== "ok") throw new Error();
    notice.value = "goalSaved";
  } catch (e) {
    notice.value =
      e instanceof ApiError && [401, 403].includes(e.status)
        ? "forbidden"
        : "goalError";
  } finally {
    draft.value = undefined;
    busy.value = false;
    await refetch();
  }
}
watch(
  () => props.admin,
  () => {
    draft.value = undefined;
  },
);
const { t, locale } = useI18n();
const { data, error, isFetching, refetch } = useQuery({
  queryKey: ["protection"],
  gcTime: 0,
  retry: false,
  networkMode: "always",
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
  queryFn: ({ signal }) => request<Overview>("protection", { signal }),
});
function date(ms: number) {
  return new Date(ms).toLocaleString(locale.value);
}
</script>
<template>
  <section class="protection">
    <ElDialog
      v-if="draft && admin"
      :model-value="true"
      :title="t('goalEdit') + ' · ' + draft.dataset"
      width="480px"
      :close-on-click-modal="false"
      :close-on-press-escape="!busy"
      :show-close="!busy"
      @close="draft = undefined"
    >
      <p>{{ t("goalHint") }}</p>
      <div v-for="(kind, i) in kinds" :key="kind" class="field">
        <span>{{ t("goal_" + kind) }}</span>
        <ElInputNumber
          v-model="draft.hours[i]"
          :aria-label="t('goal_' + kind)"
          :precision="0"
          :min="0"
          :max="87600"
          :disabled="busy || draft.excluded"
        />
      </div>
      <ElCheckbox v-model="draft.excluded" :disabled="busy">{{
        t("goalExclude")
      }}</ElCheckbox>
      <template #footer
        ><ElButton :disabled="busy" @click="draft = undefined">{{
          t("cancel")
        }}</ElButton>
        <ElButton
          type="primary"
          :loading="busy"
          :disabled="!draft.hours.every(Number.isInteger)"
          @click="save"
          >{{ t("goalSave") }}</ElButton
        ></template
      >
    </ElDialog>
    <p v-if="notice" :role="notice === 'goalSaved' ? 'status' : 'alert'">
      {{ t(notice) }}
    </p>
    <header>
      <span>{{ t("poNote") }}</span><ElButton
        :loading="isFetching"
        @click="
          notice = '';
          refetch();
        "
        >{{ t("refresh") }}</ElButton
      >
    </header>
    <p role="status" v-if="isFetching">{{ t("loading") }}</p>
    <p role="alert" v-else-if="error">
      {{
        t(
          error instanceof ApiError && [401, 403].includes(error.status)
            ? "forbidden"
            : "poError",
        )
      }}
    </p>
    <template v-else-if="data">
      <p role="alert" v-if="data.partial">{{ t("poPartial") }}</p>
      <p v-if="data.skipped.length">
        {{ t("poSkip") }} · {{ data.skipped.join(", ") }}
      </p>
      <p v-if="data.failed.length">
        {{ t("snapshotFailed", { names: data.failed.join(", ") }) }}
      </p>
      <p v-if="!data.rows.length && !data.partial">{{ t("empty") }}</p>
      <ResourceList
        v-if="data.rows.length"
        :rows="data.rows"
        :search-text="
          (r) =>
            [
              r.dataset,
              r.latest,
              ...r.copies,
              ...r.plans.flatMap((p) => [p.timer, p.target]),
            ].join(' ')
        "
        :search-target="(r) => r.dataset"
        :filters="[
          {
            key: 'goal',
            label: label('gap'),
            options: [
              'overdue',
              'missing',
              'unknown',
              'met',
              'excluded',
              'disabled',
            ].map((value) => ({ value, label: t('goal_' + value) })),
            matches: (r, v) =>
              v === 'excluded'
                ? r.goal?.excluded
                : r.checks?.some((c) => c.state === v),
          },
          {
            key: 'kind',
            label: label('method'),
            options: ['snapshot', 'local', 'push', 'pull', 'drill'].map(
              (value) => ({ value, label: t('poKind_' + value) }),
            ),
            matches: (r, v) => r.plans.some((p) => p.kind === v),
          },
          {
            key: 'result',
            label: label('result'),
            options: ['failed', 'success', 'stopped', 'unknown'].map(
              (value) => ({
                value,
                label: t(value === 'stopped' ? 'runStopped' : value),
              }),
            ),
            matches: (r, v) => r.plans.some((p) => p.result === v),
          },
        ]"
        :matches="
          (r, f) =>
            !f.kind ||
            !f.result ||
            r.plans.some((p) => p.kind === f.kind && p.result === f.result)
        "
        v-slot="{ rows }"
        ><table class="q-table">
          <thead>
            <tr>
              <th>{{ t("datasets") }}</th>
              <th>{{ t("poPoints") }}</th>
              <th>{{ t("poPlans") }}</th>
              <th>{{ t("drill") }}</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="r in rows"
              :data-search-target="r.dataset"
              :key="r.dataset"
            >
              <td>
                <strong>{{ r.dataset }}</strong>
                <div>{{ t("po_" + r.state) }}</div>
                <strong v-if="r.goal?.excluded">{{
                  t("goal_excluded")
                }}</strong>
                <template v-else>
                  <div
                    v-for="(check, i) in r.checks"
                    :key="check.kind"
                    :class="{ danger: check.state === 'overdue' }"
                  >
                    {{ t("goal_" + check.kind) }} ·
                    <template v-if="r.goal.hours[i]"
                      >{{ t("goalHours", { n: r.goal.hours[i] }) }} · </template
                    >{{ t("goal_" + check.state) }}
                  </div>
                </template>
                <ElButton
                  v-if="admin && r.identity"
                  link
                  type="primary"
                  @click="edit(r)"
                  >{{ t("goalEdit") }}</ElButton
                >
                <strong
                  v-if="
                    r.plans.some(
                      (p) =>
                        ['local', 'push', 'pull'].includes(p.kind) &&
                        p.result === 'failed',
                    )
                  "
                  class="danger"
                  >{{ t("poFailure") }}</strong
                >
              </td>
              <td>
                <RouterLink
                  v-if="r.count"
                  :to="{
                    path: '/zfs/snapshots',
                    query: { dataset: r.dataset },
                  }"
                  >{{ r.count }} · {{ r.latest }}</RouterLink
                >
                <span v-else>{{
                  r.state === "unknown" ? t("unknown") : 0
                }}</span>
                <div v-if="r.latest">{{ date(r.created) }}</div>
                <div v-if="r.offsite">
                  {{ t("goal_offsite") }} · {{ date(r.offsite) }}
                </div>
                <details v-if="r.copies.length">
                  <summary>{{ t("po_copy") }} · {{ r.copies.length }}</summary>
                  <div v-for="copy in r.copies" :key="copy">{{ copy }}</div>
                </details>
              </td>
              <td>
                <ProtectionPlans :admin="admin" :plans="r.plans" /><span
                  v-if="!r.plans.length"
                  >{{ t(data.partial ? "unknown" : "poNoPlans") }}</span
                >
              </td>
              <td>
                <strong
                  v-if="
                    !r.drills.some(
                      (d) => d.current && d.end && d.result === 'verified',
                    )
                  "
                  >{{ t("poUnverified") }}</strong
                >
                <article v-for="d in r.drills" :key="d.point + d.at + d.end">
                  <b>{{ d.point }}</b>
                  <div>{{ t("poStart") }} · {{ date(d.at) }}</div>
                  <div>
                    {{ t("poEnd") }} · {{ d.end ? date(d.end) : t("unknown") }}
                  </div>
                  <div>
                    {{ t("drill_" + d.result) }} ·
                    {{ t(d.readable ? "drillReadable" : "drillUnread") }}
                  </div>
                  <div>
                    {{ t("sample_" + d.integrity) }} · {{ t("poSamples") }}
                    {{ d.samples }}
                  </div>
                  <strong v-if="!d.current">{{ t("drillPast") }}</strong>
                </article>
              </td>
            </tr>
          </tbody>
        </table></ResourceList
      >
      <template v-if="data.cloud.length"
        ><h3>{{ t("cloud") }}</h3>
        <p>{{ t("poCloud") }}</p>
        <ProtectionPlans :admin="admin" :plans="data.cloud"
      /></template>
    </template>
  </section>
</template>
<style scoped>
.protection {
  overflow-wrap: anywhere;
  line-height: 1.6;
}
header {
  display: flex;
  align-items: center;
  gap: 24px;
  justify-content: space-between;
  margin-bottom: 16px;
}
table {
  table-layout: fixed;
}
td {
  vertical-align: top;
}
th:first-child {
  width: 24%;
}
th:nth-child(3) {
  width: 28%;
}
summary {
  cursor: pointer;
  color: var(--el-color-primary);
}
article + article {
  margin-top: 12px;
}
.field {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin: 12px 0;
}
.danger {
  display: block;
  color: var(--el-color-danger);
}
</style>
