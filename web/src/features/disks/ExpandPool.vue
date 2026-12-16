<script setup lang="ts">
import { storageMessages } from "../zfs/storageMessages";
import { poolDisks } from "./poolDisks";
import "element-plus/theme-chalk/el-input.css";
import "element-plus/theme-chalk/el-select.css";
import "element-plus/theme-chalk/el-option.css";
import { ElButton, ElInput, ElSelect, ElOption } from "element-plus";
import { computed, ref, onBeforeUnmount } from "vue";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/zfs/create"]["post"];
type Body = Endpoint["requestBody"]["content"]["application/json"];
type Report = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Group = Body["change"]["groups"][number];
type Disk =
  paths["/api/disks"]["get"]["responses"][200]["content"]["application/json"]["data"]["items"][number];
const props = defineProps<{
  items: Disk[];
  capacity: (n?: number) => string;
}>();
const emit = defineEmits<{ refresh: [] }>();
const { t: label } = useI18n({ messages: storageMessages });
const { t, te } = useI18n();
const name = ref(""),
  password = ref(""),
  confirmName = ref(""),
  notice = ref(""),
  busy = ref(false);
const report = ref<Report>(),
  preview = ref<Body["change"]>(),
  check = ref("");
const disks = computed(() => poolDisks(props.items));
const selected = ref<string[]>([]),
  target = ref("");
const controller = new AbortController();
const replacing = computed(() => target.value.startsWith("replace-"));
const guid = computed(() => target.value.replace(/^replace-/, ""));
const group = computed(() =>
  report.value?.layout?.find((g) =>
    replacing.value ? g.leaves.includes(guid.value) : g.id === guid.value,
  ),
);
const mode = computed(() =>
  !target.value
    ? "add"
    : replacing.value
      ? "replace"
      : group.value?.kind.startsWith("raidz")
        ? "widen"
        : group.value?.kind === "single"
          ? "convert"
          : "extend",
);
const draft = computed<Group>(() => ({
  kind: group.value ? "single" : (report.value?.layout?.[0]?.kind ?? "single"),
  members: selected.value.map((id) => ({
    target: id,
    name: disks.value.find((d) => d.fingerprint === id)?.name ?? "",
  })),
}));
const homogeneous = computed(() =>
  report.value?.layout?.every(
    (g) => g.kind === draft.value.kind && g.members.length === width.value,
  ),
);
const width = computed(() =>
  group.value ? 1 : report.value?.layout?.[0]?.members.length,
);
function clear() {
  preview.value = undefined;
  password.value = confirmName.value = notice.value = "";
}
function reset() {
  clear();
  report.value = undefined;
  selected.value = [];
  target.value = check.value = "";
}
onBeforeUnmount(() => {
  controller.abort();
  reset();
});
async function run(action: "inspect" | "preview" | "confirm" | "check") {
  if (busy.value) return;
  const confirmed = action === "confirm";
  const old = report.value;
  const change: Body["change"] = confirmed
    ? { ...preview.value!, confirmed, check: old?.check, ticket: old?.ticket }
    : {
        name: name.value,
        allowWake: true,
        mode: action === "preview" ? mode.value : action,
        groups: action === "preview" ? [draft.value] : [],
        poolID: action === "inspect" ? undefined : old?.poolID,
        vdev: action === "preview" ? guid.value : undefined,
        check: action === "check" ? check.value : undefined,
      };
  const body: Body = {
    change,
    password: password.value,
    confirmName: confirmName.value,
  };

  busy.value = true;
  clear();
  const signal = controller.signal;
  try {
    if (confirmed) {
      check.value = old!.check!;
    }
    const r = await request<Report>("zfs/create", {
      ...(await write(body, signal)),
      signal,
    });
    if (signal.aborted) return;
    if (
      ["preview", "inspected", "running", "complete", "failed"].includes(r.code)
    ) {
      if (
        !r.poolID ||
        !r.size ||
        !r.layout?.length ||
        r.layout.some((g) => !g.id || !g.members?.length) ||
        (change.poolID && change.poolID !== r.poolID)
      )
        throw new Error();
      if (action === "inspect" && r.code === "inspected") {
        check.value = r.check ?? "";
      } else if (
        action === "preview" &&
        r.code === "preview" &&
        r.ticket &&
        r.check &&
        (change.mode !== "add" || !!r.capacity) &&
        Number.isInteger(r.tolerance)
      ) {
        preview.value = change;
      } else if (
        !(confirmed || action === "check") ||
        !["running", "complete", "failed"].includes(r.code)
      )
        throw new Error();
      report.value = r;
    } else if (
      r.code === "unknown" &&
      r.poolID === change.poolID &&
      r.layout?.length
    )
      report.value = r;
    notice.value = te("expand_" + r.code)
      ? "expand_" + r.code
      : te("transfer_" + r.code)
        ? "transfer_" + r.code
        : "expand_unknown";
  } catch (e) {
    notice.value =
      (confirmed &&
        (!(e instanceof ApiError) || e.code !== "invalid_credentials")) ||
      action === "check"
        ? "expand_unknown"
        : message(e);
  } finally {
    busy.value = false;
    // 断线后刷新磁盘清单可能卸载本组件，先保留未知提示和只读核对入口。
    if (
      (confirmed || action === "check") &&
      !signal.aborted &&
      notice.value === "expand_complete"
    )
      emit("refresh");
  }
}
</script>
<template>
  <details :aria-busy="busy">
    <summary>{{ t("expandPool") }}</summary>
    <ol
      class="stages"
      v-if="!busy && (!report || report.code === 'inspected' || preview)"
    >
      <li
        v-for="(step, index) in ['inspect', 'choose', 'confirm']"
        :key="step"
        :aria-current="
          step === (preview ? 'confirm' : report ? 'choose' : 'inspect')
            ? 'step'
            : undefined
        "
      >
        {{ index + 1 }} · {{ label(step) }}
      </li>
    </ol>
    <p>{{ t("expandRules") }}</p>
    <p v-if="notice" role="alert">{{ t(notice) }}</p>
    <p v-if="busy" role="status">{{ t("fetching") }}</p>
    <template v-else-if="!report">
      <label
        >{{ t("poolName") }}<ElInput v-model="name" maxlength="63"
      /></label>
      <ElButton type="primary" :disabled="!name" @click="run('inspect')">{{
        t("expandRead")
      }}</ElButton>
    </template>
    <template v-else>
      <h3>
        {{ name }} · {{ report.poolID }} ·
        {{ t("expandSize", { size: capacity(report.size) }) }}
      </h3>
      <p v-if="report.code === 'preview' && !preview">
        {{ t("expandPrevious") }}
      </p>
      <ul>
        <li v-for="g in report.layout" :key="g.id">
          {{ t("vdev_" + g.kind) }} · {{ g.id }} · {{ g.members.join(", ") }}
        </li>
      </ul>
      <p v-if="report.replacing">
        {{ t("expandReplacing", { id: report.replacing }) }}
      </p>
      <p
        v-if="
          report.progress?.kind === 'RAIDZ' && report.progress.state !== 'NONE'
        "
      >
        {{ t("expandReflow") }} · {{ t("scan_" + report.progress.state) }} ·
        {{ capacity(report.progress.examined) }} /
        {{ capacity(report.progress.total) }}
      </p>
      <p v-if="report.progress?.kind === 'RESILVER'">
        {{ t("expandProgress") }} · {{ t("scan_" + report.progress.state) }} ·
        {{ capacity(report.progress.examined) }} /
        {{ capacity(report.progress.total) }}
      </p>
      <template v-if="preview">
        <strong
          >{{ t("expand_" + preview.mode) }} ·
          {{ preview.vdev || t("vdev_" + preview.groups[0].kind) }}</strong
        >
        <p v-if="preview.mode === 'replace'">
          {{ group?.members[group.leaves.indexOf(guid)] }}
        </p>
        <p v-if="preview.mode === 'replace' || preview.mode === 'widen'">
          {{ t("expandParity", { count: report.tolerance }) }}
        </p>
        <p v-else>
          {{
            t("expandImpact", {
              size: capacity(report.capacity),
              count: report.tolerance,
            })
          }}
        </p>
        <p v-if="preview.mode === 'add'">{{ t("poolEstimateHint") }}</p>
        <p role="alert">{{ t("expandRisk_" + preview.mode) }}</p>
        <p v-if="!report.tolerance" role="alert">{{ t("poolNoProtection") }}</p>
        <p v-for="m in preview.groups[0].members" :key="m.target">
          {{ m.name }} · {{ m.target }}
        </p>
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
        <ElButton
          type="danger"
          :disabled="confirmName !== name || !password"
          @click="run('confirm')"
          >{{ t("expandConfirm") }}</ElButton
        >
      </template>
      <template v-else>
        <ElButton v-if="check" @click="run('check')">{{
          t("expandCheck")
        }}</ElButton>
        <template v-if="report.code === 'inspected'">
          <p v-if="!disks.length">{{ t("poolNoDisks") }}</p>
          <template v-else>
            <label
              >{{ t("expandAction")
              }}<ElSelect
                v-model="target"
                :aria-label="t('expandAction')"
                @change="selected = []"
              >
                <ElOption value="" :label="t('expand_add')" />
                <template v-for="g in report.layout" :key="g.id">
                  <ElOption
                    :value="g.id"
                    :label="
                      t(
                        g.kind === 'single'
                          ? 'expand_convert'
                          : g.kind === 'mirror'
                            ? 'expand_extend'
                            : 'expand_widen',
                      ) +
                      ' · ' +
                      g.kind +
                      ' · ' +
                      g.id
                    "
                  />
                  <ElOption
                    v-for="(leaf, i) in g.leaves"
                    :key="'replace-' + leaf"
                    :value="'replace-' + leaf"
                    :label="
                      t('expand_replace') + ' · ' + g.members[i] + ' · ' + leaf
                    "
                  /> </template></ElSelect
            ></label>
            <p>
              {{ t("expand_" + mode) }} · {{ t("vdev_" + draft.kind) }} ×
              {{ width }}
            </p>
            <p v-if="mode === 'add' && !homogeneous" role="alert">
              {{ t("expand_unsupported") }}
            </p>
            <ElSelect
              multiple
              v-model="selected"
              :multiple-limit="width"
              :aria-label="t('poolMembers')"
              :placeholder="t('poolMembers')"
            >
              <ElOption
                v-for="d in disks"
                :key="d.name"
                :value="d.fingerprint!"
                :label="
                  [
                    d.name,
                    d.model,
                    label('raw') + ' ' + capacity(d.capacity),
                    d.fingerprint?.slice(0, 12),
                  ].join(' · ')
                "
              />
            </ElSelect>
            <ElButton
              type="primary"
              :disabled="
                (mode === 'add' && !homogeneous) ||
                selected.length !== width ||
                draft.members.some((m) => !m.name)
              "
              @click="run('preview')"
              >{{ t("poolPreview") }}</ElButton
            >
          </template>
        </template>
      </template>
      <ElButton @click="reset">{{ t("cancel") }}</ElButton>
    </template>
  </details>
</template>
<style scoped lang="scss">
@use "./poolStages";
details {
  margin-block: 1rem;
  overflow-wrap: anywhere;
}
summary {
  cursor: pointer;
  font-weight: 600;
}
label,
.el-select {
  display: block;
  max-width: 42rem;
  margin: 12px 0;
}
</style>
