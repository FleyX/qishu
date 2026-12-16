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
const { t } = useI18n();
const kinds = [
  "single",
  "stripe",
  "mirror",
  "raidz1",
  "raidz2",
  "raidz3",
  "log",
  "cache",
  "spare",
];
const disks = computed(() => poolDisks(props.items));
const compatibility = ref<"off" | "legacy">("off");
const name = ref(""),
  groups = ref<{ kind: Group["kind"]; ids: string[] }[]>([
    { kind: "single", ids: [] },
  ]);
const draft = computed(() =>
  groups.value.map((g) => ({
    kind: g.kind,
    members: g.ids.map((target) => ({
      name: disks.value.find((d) => d.fingerprint === target)?.name ?? "",
      target,
    })),
  })),
);
const ready = computed(
  () =>
    name.value &&
    draft.value.every(
      (g) => g.members.length && g.members.every((m) => m.name),
    ),
);
const preview = ref<Body["change"]>(),
  report = ref<Report>(),
  password = ref(""),
  confirmName = ref(""),
  busy = ref(false),
  notice = ref("");
const controller = new AbortController();
function reset() {
  preview.value = report.value = undefined;
  password.value = confirmName.value = notice.value = "";
}
onBeforeUnmount(() => {
  controller.abort();
  reset();
});
async function act(confirmed: boolean) {
  if (busy.value || confirmed !== !!preview.value) return;
  const change = preview.value ?? {
    name: name.value,
    groups: draft.value,
    compatibility: compatibility.value,
    allowWake: true,
  };
  const body: Body = {
    change: { ...change, confirmed, ticket: report.value?.ticket },
    confirmName: confirmName.value,
    password: password.value,
  };
  busy.value = true;
  reset();
  try {
    const signal = controller.signal;
    const r = await request<Report>("zfs/create", {
      ...(await write(body, signal)),
      signal,
    });
    if (signal.aborted) return;
    if (
      !confirmed &&
      r.code === "preview" &&
      r.ticket &&
      r.capacity &&
      Number.isInteger(r.tolerance)
    ) {
      preview.value = change;
      report.value = r;
    } else if (
      ["blocked", "changed", "unavailable", "unknown"].includes(r.code) ||
      (confirmed && r.code === "complete")
    )
      notice.value = "pool_" + r.code;
    else throw new Error();
  } catch (e) {
    notice.value =
      confirmed &&
      (!(e instanceof ApiError) ||
        (![400, 429].includes(e.status) && e.code !== "invalid_credentials"))
        ? "pool_unknown"
        : message(e);
  } finally {
    busy.value = false;
    if (notice.value === "pool_complete" && !controller.signal.aborted)
      emit("refresh");
  }
}
</script>
<template>
  <details :aria-busy="busy">
    <summary>{{ t("createPool") }}</summary>
    <ol class="stages" v-if="!busy">
      <li
        v-for="(step, index) in ['choose', 'confirm']"
        :key="step"
        :aria-current="
          step === (preview ? 'confirm' : 'choose') ? 'step' : undefined
        "
      >
        {{ index + 1 }} · {{ label(step) }}
      </li>
    </ol>
    <p>{{ t("poolRules") }}</p>
    <p v-if="busy" role="status">{{ t("fetching") }}</p>
    <template v-else-if="preview && report">
      <h3>
        {{ preview.name }} ·
        {{ t("poolEstimate", { size: capacity(report.capacity) }) }}
      </h3>
      <p>
        {{ t("compatibility") }} · {{ t("profile_" + preview.compatibility) }}
      </p>
      <p>{{ t("poolEstimateHint") }}</p>
      <strong :class="{ danger: !report.tolerance }">{{
        report.tolerance
          ? t("poolTolerance", { count: report.tolerance })
          : t("poolNoProtection")
      }}</strong>
      <ul>
        <li v-for="(g, i) in preview.groups" :key="i">
          {{ t("vdev_" + g.kind) }}
          <div v-for="m in g.members" :key="m.target">
            {{ m.name }} · {{ m.target }}
          </div>
        </li>
      </ul>
      <label
        >{{ t("poolConfirmName", { name: preview.name })
        }}<ElInput v-model="confirmName" autocomplete="off"
      /></label>
      <label
        >{{ t("password")
        }}<ElInput
          type="password"
          autocomplete="current-password"
          v-model="password"
      /></label>
      <ElButton @click="reset">{{ t("cancel") }}</ElButton>
      <ElButton
        type="danger"
        :disabled="confirmName !== preview.name || !password"
        @click="act(true)"
        >{{ t("poolConfirm") }}</ElButton
      >
    </template>
    <p v-else-if="!disks.length">{{ t("poolNoDisks") }}</p>
    <template v-else>
      <label
        >{{ t("poolNewName") }}<ElInput v-model="name" maxlength="63"
      /></label>
      <label
        >{{ t("compatibility")
        }}<ElSelect v-model="compatibility" :aria-label="t('compatibility')"
          ><ElOption
            v-for="v in ['off', 'legacy']"
            :key="v"
            :value="v"
            :label="t('profile_' + v)" /></ElSelect
      ></label>
      <fieldset v-for="(g, i) in groups" :key="i">
        <legend>{{ t("poolGroup", { index: i + 1 }) }}</legend>
        <ElSelect v-model="g.kind" :aria-label="t('poolRole')"
          ><ElOption
            v-for="k in kinds"
            :key="k"
            :value="k"
            :label="t('vdev_' + k)"
        /></ElSelect>
        <ElSelect
          v-model="g.ids"
          multiple
          :aria-label="t('poolMembers')"
          :placeholder="t('poolMembers')"
          ><ElOption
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
            :disabled="
              groups.some(
                (other) => other !== g && other.ids.includes(d.fingerprint!),
              )
            "
        /></ElSelect>
        <ElButton v-if="groups.length > 1" @click="groups.splice(i, 1)">{{
          t("poolRemove")
        }}</ElButton>
      </fieldset>
      <ElButton
        :disabled="groups.length >= 32"
        @click="groups.push({ kind: groups[0].kind, ids: [] })"
        >{{ t("poolAdd") }}</ElButton
      >
      <ElButton type="primary" :disabled="!ready" @click="act(false)">{{
        t("poolPreview")
      }}</ElButton>
    </template>
    <p v-if="notice" role="alert">{{ t(notice) }}</p>
  </details>
</template>
<style scoped lang="scss">
@use "./poolStages";
summary {
  cursor: pointer;
  font-weight: 600;
}
details {
  margin-block: 1rem;
  overflow-wrap: anywhere;
}
fieldset,
label {
  display: block;
  margin: 12px 0;
  max-width: 42rem;
  border-color: var(--el-border-color);
}
.el-select {
  margin-bottom: 8px;
}
.danger {
  color: var(--el-color-danger);
}
</style>
