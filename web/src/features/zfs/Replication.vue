<script setup lang="ts">
import { ref, watch } from "vue";
import { ElButton, ElDialog } from "element-plus";
import "element-plus/theme-chalk/el-dialog.css";
import { useI18n } from "vue-i18n";
import { ApiError, request } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
import ResourceList from "../../components/ResourceList.vue";
import ReplicaEditor from "./ReplicaEditor.vue";
import RecoveryDrill from "./RecoveryDrill.vue";
import TransferRuns from "./TransferRuns.vue";

type Result =
  paths["/api/tasks/editor"]["post"]["responses"][200]["content"]["application/json"]["data"];
type Task = NonNullable<Result["replicaTasks"]>[number];
type Action = "repCreate" | "repEdit" | "keyManage" | "drill";
const props = defineProps<{ admin: boolean }>();
const { t } = useI18n();
const action = ref<Action>(),
  task = ref<Task>(),
  data = ref<Result>(),
  pending = ref(false),
  error = ref(""),
  notice = ref(""),
  denied = ref(false),
  runs = ref(0);
const editor = ref<{ isBusy: () => boolean }>();
function dismiss() {
  if (!editor.value?.isBusy()) close();
}
let generation = 0;
function close() {
  action.value = undefined;
  task.value = undefined;
}
function revoke() {
  generation++;
  close();
  pending.value = false;
  data.value = undefined;
  notice.value = error.value = "";
  denied.value = true;
}
function open(key: Action, row?: Task) {
  notice.value = "";
  task.value = row;
  action.value = key;
}
async function refresh() {
  const id = ++generation;
  pending.value = true;
  error.value = "";
  try {
    const result = await request<Result>(
      "tasks/editor",
      await write({ action: "listReplication", draft: {} }),
    );
    if (id !== generation) return;
    if (result.code !== "ok") throw new Error();
    data.value = result;
  } catch (e) {
    if (id !== generation) return;
    data.value = undefined;
    if (e instanceof ApiError && [401, 403].includes(e.status)) revoke();
    else error.value = message(e);
  } finally {
    if (id === generation) pending.value = false;
  }
}
function saved(key: string) {
  close();
  notice.value = key;
  runs.value++;
  void refresh();
}
watch(
  () => props.admin,
  (admin) => {
    revoke();
    if (admin) {
      denied.value = false;
      void refresh();
    }
  },
  { immediate: true, flush: "sync" },
);
</script>
<template>
  <p v-if="!admin || denied" role="alert">
    {{ t(admin ? "forbidden" : "adminOnly") }}
  </p>
  <template v-else>
    <section class="q-panel">
      <header>
        <h2>{{ t("repTasks") }}</h2>
        <ElButton type="primary" @click="open('repCreate')">{{
          t("repCreate")
        }}</ElButton>
        <ElButton @click="open('keyManage')">{{ t("keyManage") }}</ElButton>
        <ElButton @click="open('drill')">{{ t("drill") }}</ElButton>
        <ElButton :loading="pending" @click="refresh">{{
          t("refresh")
        }}</ElButton>
      </header>
      <p role="status" v-if="notice">{{ t(notice) }}</p>
      <ResourceList
        :rows="data?.replicaTasks ?? []"
        :pending="pending"
        :error="error ? t(error) : ''"
        :partial="data?.replicaPartial ? t('poPartial') : ''"
        :search-text="
          (p) => [p.timer, p.peer, p.source, p.target, p.calendar].join(' ')
        "
        v-slot="{ rows }"
      >
        <table class="q-table">
          <thead>
            <tr>
              <th
                v-for="key in [
                  'poPlans',
                  'repDirection',
                  'rep_source',
                  'rep_target',
                  'operation',
                ]"
                :key="key"
              >
                {{ t(key) }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in rows" :key="row.timer">
              <td>
                {{ row.timer }}
                <div>{{ row.calendar }} {{ row.window }}</div>
              </td>
              <td>
                {{
                  t(
                    row.direction === "push"
                      ? "repPush"
                      : row.direction === "pull"
                        ? "repPull"
                        : "repLocal",
                  )
                }}
                {{ row.peer }}
              </td>
              <td>
                {{ row.source }}
                <div v-if="row.recursive">{{ t("sc_recursive") }}</div>
              </td>
              <td>{{ row.target }}</td>
              <td>
                <ElButton :disabled="pending" @click="open('repEdit', row)">{{
                  t("repEdit")
                }}</ElButton>
              </td>
            </tr>
          </tbody>
        </table>
      </ResourceList>
    </section>
    <TransferRuns :key="runs" initial-open @denied="revoke" />
    <ElDialog
      :model-value="!!action"
      :title="action ? t(action) : ''"
      width="min(760px,90vw)"
      top="5vh"
      destroy-on-close
      :close-on-click-modal="false"
      :show-close="!editor?.isBusy()"
      :close-on-press-escape="!editor?.isBusy()"
      @update:model-value="dismiss"
    >
      <RecoveryDrill ref="editor" v-if="action === 'drill'" @denied="revoke" />
      <ReplicaEditor
        ref="editor"
        v-else-if="action"
        :key="action"
        :task="task"
        :credentials="action === 'keyManage'"
        @saved="saved"
        @denied="revoke"
      />
      <template #footer
        ><ElButton :disabled="editor?.isBusy()" @click="dismiss">{{
          t("cancel")
        }}</ElButton></template
      >
    </ElDialog>
  </template>
</template>
<style scoped>
header {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
h2 {
  margin-right: auto;
}
header :deep(.el-button) {
  margin-left: 0;
}
td {
  overflow-wrap: anywhere;
}
</style>
