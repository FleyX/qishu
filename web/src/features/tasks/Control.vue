<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { ElButton, ElInput } from "element-plus";
import { useQueryClient } from "@tanstack/vue-query";
import { ApiError, request } from "../../api";
import { message, write } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/tasks/editor"]["post"];
type Query = Endpoint["requestBody"]["content"]["application/json"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Action = Exclude<
  Query["action"],
  "compare" | "open" | "save" | "preview" | "inspect"
>;
const props = defineProps<{
  name: string;
  smart?: boolean;
  scheduleOnly?: boolean;
}>();
const emit = defineEmits<{ busy: [value: boolean]; changed: []; denied: [] }>();
let active = true;
onBeforeUnmount(() => {
  active = false;
  reset();
});
const { t, te } = useI18n();
const client = useQueryClient();
const state = ref<Result["control"]>(),
  pending = ref<Action>(),
  busy = ref(false),
  notice = ref(""),
  deleted = ref(false),
  success = ref("");
const password = ref(""),
  confirmName = ref("");
const privileged = computed(
  () =>
    state.value?.user === "root" &&
    (pending.value === "enable" || pending.value === "run"),
);
function reset() {
  pending.value = undefined;
  password.value = "";
  confirmName.value = "";
}
watch(busy, (value) => emit("busy", value), { flush: "sync" });
let revision = "";
async function load(action?: Action) {
  if (busy.value) return;
  busy.value = true;
  const credentials = privileged.value
    ? { password: password.value, confirmName: confirmName.value }
    : undefined;
  reset();
  notice.value = "";
  success.value = "";
  state.value = undefined;
  const send = async (a: Query["action"]) => {
    const body: Query = {
      action: a,
      version: props.smart ? "smart" : undefined,
      ...(a === "inspect" ? {} : credentials),
      confirmed: a !== "inspect",
      draft: {
        name: props.name,
        revision: a === "inspect" ? "" : revision,
        user: "",
        script: "",
        reference: "",
        boot: 0,
        calendar: "",
        persistent: false,
      },
    };
    const init = await write(body);
    if (!active) throw new Error();
    return request<Result>("tasks/editor", init);
  };
  try {
    if (action) {
      if ((await send(action)).code !== "ok") throw new Error();
      success.value = action === "run" ? "controlStarted" : "controlDone";
      if (action === "delete") {
        deleted.value = true;
        return;
      }
    }
    const r = await send("inspect");
    if (
      props.scheduleOnly &&
      (r.draft.name !== props.name || r.control?.user !== "root")
    )
      throw new Error();
    if (r.code !== "ok" || !r.control || !r.draft.revision) throw new Error();
    revision = r.draft.revision;
    state.value = r.control;
  } catch (e) {
    if (
      e instanceof ApiError &&
      ([401, 403].includes(e.status) ||
        [
          "invalid_credentials",
          "rate_limited",
          "confirmation_required",
          "invalid_request",
        ].includes(e.code))
    ) {
      const wrongPassword =
        e.status === 401 && e.code === "invalid_credentials";
      if (!wrongPassword && [401, 403].includes(e.status)) emit("denied");
      success.value = "";
      notice.value = wrongPassword ? "wrong_current_password" : message(e);
    } else if (
      e instanceof ApiError &&
      e.code.startsWith("editor_") &&
      te(e.code)
    )
      notice.value = e.code;
    else
      notice.value =
        action && !success.value ? "editor_unknown" : "editor_unavailable";
  } finally {
    busy.value = false;
    if (action) emit("changed");
    if (action) void client.invalidateQueries({ queryKey: ["tasks"] });
  }
}
onMounted(() => load());
</script>
<template>
  <section class="q-panel">
    <h2>{{ t("taskControl") }} · {{ name }}</h2>
    <template v-if="!scheduleOnly"
      ><RouterLink to="/tasks">{{ t("allTasks") }}</RouterLink>
      ·
      <RouterLink :to="{ path: '/tasks', query: { timer: name } }">{{
        t("runHistory")
      }}</RouterLink></template
    >
    <p v-if="busy" role="status">{{ t("fetching") }}</p>
    <p v-if="success" role="status">{{ t(success) }}</p>
    <p v-if="notice" role="alert">{{ t(notice) }}</p>
    <template v-if="state">
      <p>
        {{ t("editor_user") }} {{ state.user }} ·
        {{ t(state.enabled ? "controlOn" : "controlOff") }} ·
        {{ state.running ? state.invocation : t("controlIdle") }}
      </p>
      <p>
        {{ t("controlDeps") }}
        {{ state.dependencies.join(", ") || t("controlNone") }}
      </p>
      <p v-if="state.upstreamIncomplete" role="alert">
        {{ t("upstreamIncomplete") }}
      </p>
      <div v-if="state.upstream?.length || state.downstream">
        <p>
          {{ t("successParents") }}
          {{
            state.upstream?.join(", ") ||
            t(state.upstreamIncomplete ? "unknown" : "controlNone")
          }}
        </p>
        <p>
          {{ t("successChild") }} {{ state.downstream || t("controlNone") }}
        </p>
        <p>{{ t("unlinkFirst") }}</p>
      </div>
      <p v-if="state.dependencies.length" role="alert">
        {{ t("controlBlocked") }}
      </p>
      <template v-else-if="pending">
        <h3>{{ t("control_" + pending) }} · {{ name }}</h3>
        <p>{{ t("taskImpact_" + pending) }}</p>
        <div v-if="privileged">
          <p>{{ t("editor_risk", { name }) }}</p>
          <label
            >{{ t("editor_target")
            }}<ElInput v-model="confirmName" autocomplete="off"
          /></label>
          <label
            >{{ t("editor_password")
            }}<ElInput
              type="password"
              v-model="password"
              autocomplete="current-password"
          /></label>
        </div>
        <ElButton @click="reset">{{ t("cancel") }}</ElButton>
        <ElButton
          :type="
            pending === 'stop' || pending === 'delete' ? 'danger' : 'primary'
          "
          :disabled="privileged && (!password || confirmName !== name)"
          @click="load(pending)"
          >{{ t("confirm") }}</ElButton
        >
      </template>
      <template v-else>
        <ElButton @click="pending = state.enabled ? 'disable' : 'enable'">{{
          t(state.enabled ? "control_disable" : "control_enable")
        }}</ElButton>
        <template v-if="!scheduleOnly"
          ><ElButton @click="pending = state.running ? 'stop' : 'run'">{{
            t(state.running ? "control_stop" : "control_run")
          }}</ElButton>
          <ElButton
            type="danger"
            plain
            :disabled="
              state.running ||
              !!state.upstreamIncomplete ||
              !!state.upstream?.length ||
              !!state.downstream
            "
            @click="pending = 'delete'"
            >{{ t("control_delete") }}</ElButton
          ></template
        >
      </template>
    </template>
    <ElButton v-if="!busy && !pending && !deleted" @click="load()">{{
      t("refresh")
    }}</ElButton>
  </section>
</template>
<style scoped>
[role="alert"] {
  color: var(--el-color-danger);
}
label {
  display: grid;
  gap: 6px;
  margin-bottom: 12px;
  max-width: 460px;
}
section {
  max-width: 710px;
  overflow-wrap: anywhere;
}
a {
  color: var(--el-color-primary);
}
</style>
