<script setup lang="ts">
import {
  defineAsyncComponent,
  computed,
  ref,
  watch,
  onBeforeUnmount,
} from "vue";
import { useI18n } from "vue-i18n";
import { ElButton, ElInput, ElDialog, ElCheckbox } from "element-plus";
import "element-plus/theme-chalk/el-dialog.css";
import "element-plus/theme-chalk/el-checkbox.css";
import "element-plus/theme-chalk/el-input.css";
import { request, ApiError } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
import ResourceList from "../../components/ResourceList.vue";
import FileTransfer from "./FileTransfer.vue";
import TransferFields from "./TransferFields.vue";
import FileSearch from "./FileSearch.vue";
import { messages } from "./messages";
type Endpoint = paths["/api/directories"]["post"];
type Query = Endpoint["requestBody"]["content"]["application/json"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Root = NonNullable<Result["roots"]>[number];
const TextEditor = defineAsyncComponent(() => import("./TextEditor.vue"));
const editing = ref<Query>();
function openEditor(q: Query, entry: Entry) {
  editing.value = {
    action: "openText",
    path: q.path,
    revision: q.revision,
    identity: entry.identity,
    relative: [q.relative, entry.name].filter(Boolean).join("/"),
  };
}
function denied(confirmed: boolean) {
  reset();
  error.value = confirmed ? "textLost" : "denied";
}
const transfers = ref<InstanceType<typeof FileTransfer>[]>([]);
const props = defineProps<{ admin: boolean }>();
const { t, locale } = useI18n({ messages });
const { t: common } = useI18n({ useScope: "global" });
const roots = ref<Root[]>(),
  listing = ref<Result>(),
  trail = ref<Query[]>([]),
  busy = ref(false),
  error = ref(""),
  done = ref(false);
const draft = ref<Root>(),
  preview = ref<Result>(),
  revoking = ref(false);
let controller: AbortController | undefined;
type Entry = NonNullable<Result["entries"]>[number];
const operation = ref<Query>(),
  directory = ref(false),
  recursive = ref(false),
  fileBits = ref("0640"),
  password = ref(""),
  confirmPath = ref(""),
  notice = ref("");
const recovery = ref<Result["archive"]>(),
  archiveQuery = ref<Query>();
const chosenCopy = computed(() =>
  recovery.value?.records.find((item) => item.id === operation.value?.record),
);
const permanent = computed(() =>
  ["purge", "destroy", "prune", "emptyTrash", "clearHistory"].includes(
    operation.value?.action ?? "",
  ),
);
function archive(q: Query | Root, offset = 0) {
  trail.value = [];
  listing.value = undefined;
  recovery.value = undefined;
  archiveQuery.value = {
    action: "archive",
    path: q.path,
    revision: q.revision,
    offset,
  };
  return run(archiveQuery.value);
}
function manage(
  action: Query["action"],
  item?: NonNullable<Result["archive"]>["records"][number],
) {
  const q = archiveQuery.value;
  if (!q || !recovery.value) return;
  operation.value = {
    action,
    path: q.path,
    revision: q.revision,
    relative: item?.relative,
    record: item?.id,
  };
  if (action === "retention") {
    operation.value.days = recovery.value.days;
    operation.value.versions = recovery.value.versions;
  }
  error.value = notice.value = "";
}
const transferring = computed(
  () =>
    operation.value?.action === "copy" ||
    operation.value?.action === "relocate",
);
function cancelOperation() {
  if (busy.value && transferring.value) {
    controller?.abort();
    busy.value = false;
    if (preview.value) {
      reset();
      error.value = "transferUnknown";
    } else close();
    return;
  }
  close();
}
function start(
  q: Query,
  action:
    | "copy"
    | "relocate"
    | "trash"
    | "destroy"
    | "move"
    | "permissions"
    | "newFile"
    | "newDirectory",
  entry?: Entry,
) {
  const relative = [q.relative, entry?.name].filter(Boolean).join("/");
  operation.value = {
    action,
    path: q.path,
    revision: q.revision,
    relative,
    identity: entry?.identity ?? listing.value?.identity,
  };
  directory.value = !entry || entry.kind === "directory";
  if (action === "copy" || action === "relocate") {
    operation.value.destinationRoot = q.path;
    operation.value.destination = entry?.name;
  } else if (action === "permissions") {
    const mode = entry?.mode ?? listing.value?.current?.mode;
    operation.value.mode = (parseInt(mode ?? "0", 8) & 0o2777)
      .toString(8)
      .padStart(4, "0");
  } else if (action !== "trash" && action !== "destroy")
    operation.value.destination = action === "move" ? relative : "";
  error.value = notice.value = "";
  done.value = false;
}
function apply() {
  if (!operation.value) return;
  const q = { ...operation.value };
  if (transferring.value)
    q.destinationRevision = roots.value?.find(
      (r) => r.path === q.destinationRoot,
    )?.revision;
  if (recursive.value) {
    q.scope = "all";
    q.fileMode = fileBits.value;
  }
  if (recursive.value || permanent.value) {
    if (preview.value) {
      q.confirm = confirmPath.value;
      q.password = password.value;
      password.value = "";
    }
  }
  if (preview.value) {
    q.confirmed = true;
    q.ticket = preview.value.ticket;
  }
  return run(q);
}
function close() {
  operation.value = undefined;
  recursive.value = false;
  fileBits.value = "0640";
  password.value = confirmPath.value = "";
  draft.value = preview.value = undefined;
  revoking.value = false;
}
function reset() {
  editing.value = undefined;
  controller?.abort();
  notice.value = "";
  busy.value = false;
  close();
  recovery.value = archiveQuery.value = undefined;
  roots.value = listing.value = undefined;
  trail.value = [];
  error.value = "";
  done.value = false;
}
async function run(q: Query) {
  if (!props.admin || busy.value) return;
  const confirmedTransfer =
    q.confirmed && (q.action === "copy" || q.action === "relocate");
  function unknownTransfer() {
    reset();
    error.value = "transferUnknown";
  }
  const c = (controller = new AbortController());
  busy.value = true;
  error.value = "";
  done.value = false;
  try {
    const init = await write(q);
    if (c.signal.aborted) return;
    const r = await request<Result>("directories", {
      ...init,
      signal: c.signal,
    });
    if (c.signal.aborted) return;
    if (
      confirmedTransfer &&
      ![
        "ok",
        "sourceRemaining",
        "space",
        "unsafe",
        "stale",
        "failed",
        "acl",
        "unverified",
      ].includes(r.code)
    )
      return unknownTransfer();
    if (
      r.code === "preview" &&
      r.ticket &&
      (q.action === "grant" || operation.value)
    ) {
      preview.value = r;
      return;
    }
    if (operation.value && !q.confirmed && r.code === "ok") {
      error.value = "invalid_response";
      return;
    }
    if (
      operation.value &&
      q.confirmed &&
      (r.code === "queued" || r.code === "ok")
    ) {
      close();
      recovery.value = archiveQuery.value = undefined;
      trail.value = [];
      listing.value = undefined;
      notice.value =
        r.code === "queued"
          ? [common("dir_queued"), common("dir_recovery")].join(" ")
          : t("applied");
      return;
    }
    if (r.code !== "ok") {
      error.value =
        r.code === "sourceRemaining"
          ? "sourceRemaining"
          : transferring.value && r.code === "unknown"
            ? "transferUnknown"
            : r.code === "space"
              ? "space"
              : r.code === "identity"
                ? "identityError"
                : r.code === "partial"
                  ? "partial"
                  : operation.value &&
                      ["unsafe", "unverified", "acl"].includes(r.code)
                    ? "readonly"
                    : r.code === "unknown"
                      ? "unknown"
                      : "failed";
      preview.value = undefined;
      return;
    }
    if (q.action === "roots") roots.value = r.roots ?? [];
    else if (q.action === "archive") {
      if (r.archive) recovery.value = r.archive;
      else error.value = "invalid_response";
    } else if (q.action === "browse") listing.value = r;
    else {
      close();
      busy.value = false;
      await refresh();
      if (props.admin && !error.value && roots.value) done.value = true;
    }
  } catch (e) {
    if (c.signal.aborted) return;
    if (confirmedTransfer) return unknownTransfer();
    if (!(e instanceof ApiError) || [401, 403, 0].includes(e.status)) reset();
    error.value =
      e instanceof ApiError && e.status === 400
        ? "invalid"
        : q.confirmed &&
            (!(e instanceof ApiError) || !e.status || e.status >= 500)
          ? "unknown"
          : message(e);
    preview.value = undefined;
  } finally {
    if (!c.signal.aborted) busy.value = false;
  }
}
function refresh() {
  reset();
  return run({ action: "roots", path: "" });
}
function edit(root?: Root, remove = false) {
  error.value = "";
  done.value = false;
  revoking.value = remove;
  draft.value = root
    ? { ...root }
    : {
        path: "",
        revision: "",
        user: "",
        group: "",
        mode: "0750",
        fileMode: "0640",
      };
}
function submit() {
  const d = draft.value;
  if (!d) return;
  if (revoking.value)
    return run({
      action: "revoke",
      path: d.path,
      revision: d.revision,
      confirmed: true,
    });
  return run({
    action: "grant",
    ...d,
    ...(preview.value ? { confirmed: true, ticket: preview.value.ticket } : {}),
  });
}
function browse(stack: Query[]) {
  const q = stack.at(-1);
  if (!q) return;
  listing.value = undefined;
  recovery.value = archiveQuery.value = undefined;
  trail.value = stack;
  void run(q);
}
function page(q: Query, delta: number) {
  browse([
    ...trail.value.slice(0, -1),
    { ...q, offset: (q.offset ?? 0) + delta },
  ]);
}
watch(
  () => props.admin,
  (admin) => {
    if (admin) void refresh();
    else {
      const uncertain =
        error.value === "transferUnknown" ||
        (busy.value && transferring.value && preview.value);
      reset();
      if (uncertain) error.value = "transferUnknown";
    }
  },
  { immediate: true },
);
onBeforeUnmount(reset);
</script>
<template>
  <p v-if="!admin" role="alert">
    {{ common("adminOnly") }} {{ error === "transferUnknown" ? t(error) : "" }}
  </p>
  <section v-else class="files">
    <header>
      <h1>{{ common("fileManager") }}</h1>
      <ElButton :disabled="busy" @click="refresh">{{
        common("refresh")
      }}</ElButton><ElButton type="primary" :disabled="busy" @click="edit()">{{
        t("add")
      }}</ElButton>
    </header>
    <p>
      <strong>{{ t("roots") }}</strong> · {{ t("hint") }}
    </p>
    <p v-if="error && !draft && !operation" role="alert">{{ t(error) }}</p>
    <p v-if="busy && !draft && !operation" role="status">{{ t("busy") }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <p v-if="done" role="status">{{ t("done") }}</p>
    <p v-if="roots?.length === 0">{{ t("none") }}</p>
    <div v-for="root in roots" :key="root.revision" class="root">
      <div>
        <strong>{{ root.path }}</strong><br />{{ t("defaults") }} ·
        {{ root.user }} / {{ root.group }} · {{ t("mode") }} {{ root.mode }} ·
        {{ t("fileMode") }}
        {{ root.fileMode }}
      </div>
      <ElButton
        :disabled="busy"
        @click="
          browse([
            { action: 'browse', path: root.path, revision: root.revision },
          ])
        "
        >{{ t("browse") }}</ElButton
      >
      <ElButton :disabled="busy" @click="archive(root)">{{
        t("archive")
      }}</ElButton>
      <ElButton :disabled="busy" @click="edit(root)">{{ t("edit") }}</ElButton>
      <ElButton
        :disabled="busy"
        type="danger"
        plain
        @click="edit(root, true)"
        >{{ t("revoke") }}</ElButton
      >
    </div>
    <section class="q-panel" v-if="archiveQuery && recovery">
      <header>
        <h3>{{ archiveQuery.path }} · {{ t("archive") }}</h3>
        <ElButton
          v-if="archiveQuery.offset"
          :disabled="busy"
          @click="archive(archiveQuery, archiveQuery.offset - 5)"
          >{{ t("prev") }}</ElButton
        >
        <ElButton
          v-if="(archiveQuery.offset ?? 0) + 5 < recovery.count"
          :disabled="busy"
          @click="archive(archiveQuery, (archiveQuery.offset ?? 0) + 5)"
          >{{ t("next") }}</ElButton
        >
      </header>
      <p>{{ t("versionSource") }}</p>
      <p>{{ t("capacity", recovery) }}</p>
      <p>{{ t("policy", recovery) }}</p>
      <ElButton
        v-for="action in [
          'retention',
          'prune',
          'emptyTrash',
          'clearHistory',
        ] as const"
        :key="action"
        :disabled="busy"
        @click="manage(action)"
        >{{ t(action) }}</ElButton
      >
      <p v-if="!recovery.records.length">{{ t("empty") }}</p>
      <div v-for="item in recovery.records" :key="item.id" class="root">
        <div>
          {{ t(item.history ? "history" : "bin") }} ·
          <bdi>{{ item.relative }}</bdi> · {{ item.size }} B ·
          {{ new Date(item.created).toLocaleString(locale) }}
        </div>
        <ElButton :disabled="busy" @click="manage('restore', item)">{{
          t("restore")
        }}</ElButton>
        <ElButton
          type="danger"
          plain
          :disabled="busy"
          @click="manage('purge', item)"
          >{{ t("purge") }}</ElButton
        >
      </div>
    </section>
    <template v-for="q in trail.slice(-1)" :key="q.path">
      <header>
        <h3>{{ [q.path, q.relative].filter(Boolean).join("/") }}</h3>
        <ElButton
          v-if="trail.length > 1"
          :disabled="busy"
          @click="browse(trail.slice(0, -1))"
          >{{ t("back") }}</ElButton
        >
        <ElButton v-if="q.offset" :disabled="busy" @click="page(q, -100)">{{
          t("prev")
        }}</ElButton>
        <ElButton v-if="listing?.more" :disabled="busy" @click="page(q, 100)">{{
          t("next")
        }}</ElButton>
      </header>
      <div class="directory-actions" v-if="listing?.identity">
        <ElButton
          v-for="action in ['newFile', 'newDirectory', 'permissions'] as const"
          :key="action"
          :disabled="busy"
          @click="start(q, action)"
          >{{ t(action) }}</ElButton
        >
        <ElButton :disabled="busy" @click="transfers[0]?.open()">{{
          t("upload")
        }}</ElButton>
      </div>
      <FileTransfer
        v-if="listing?.identity"
        ref="transfers"
        :directory="q"
        :identity="listing.identity"
        @changed="refresh"
        @lost="
          (reason) => {
            reset();
            error = reason;
          }
        "
      />
      <FileSearch
        v-if="listing?.identity && !operation && !draft"
        :directory="q"
        :identity="listing.identity"
        @lost="
          (reason) => {
            reset();
            error = reason;
          }
        "
      />
      <p v-if="listing?.current">
        {{ t("current") }} · {{ t("ids") }} {{ listing.current.uid }} /
        {{ listing.current.gid }} · {{ t("bits") }} {{ listing.current.mode }}
      </p>
      <ResourceList
        v-if="listing?.entries?.length"
        :rows="listing.entries"
        :page-size="listing.entries.length"
        :search-text="(entry) => entry.name"
        :placeholder="t('pageName')"
        :filters="[
          {
            key: 'kind',
            label: t('kind'),
            options: ['directory', 'file', 'link', 'special'].map((value) => ({
              value,
              label: t(value),
            })),
            matches: (entry, value) => entry.kind === value,
          },
        ]"
        v-slot="{ rows }"
      >
        <table class="q-table">
          <thead>
            <tr>
              <th
                v-for="k in [
                  'name',
                  'kind',
                  'size',
                  'ids',
                  'bits',
                  'modified',
                  'actions',
                ]"
                :key="k"
              >
                {{ t(k) }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="entry in rows" :key="entry.name">
              <td>
                <ElButton
                  v-if="entry.kind === 'directory' && entry.identity"
                  :disabled="busy"
                  link
                  type="primary"
                  @click="
                    browse([
                      ...trail,
                      {
                        ...q,
                        relative: [q.relative, entry.name]
                          .filter(Boolean)
                          .join('/'),
                        identity: entry.identity,
                        offset: 0,
                      },
                    ])
                  "
                  >{{ entry.name }}</ElButton><bdi v-else>{{ entry.name }}</bdi>
              </td>
              <td>{{ t(entry.kind) }}</td>
              <td>{{ entry.size }}</td>
              <td>{{ entry.uid }} / {{ entry.gid }}</td>
              <td>{{ entry.mode }}</td>
              <td>{{ new Date(entry.modified).toLocaleString(locale) }}</td>
              <td>
                <ElButton
                  v-if="entry.kind === 'file' && entry.identity"
                  link
                  type="primary"
                  :disabled="busy"
                  @click="transfers[0]?.open(entry)"
                  >{{ t("download") }}</ElButton
                >
                <template v-if="entry.identity"
                  ><ElButton
                    v-if="entry.kind === 'file'"
                    link
                    type="primary"
                    :disabled="busy"
                    @click="openEditor(q, entry)"
                    >{{ t("openText") }}</ElButton
                  ><ElButton
                    v-for="action in [
                      'move',
                      'copy',
                      'relocate',
                      'permissions',
                      'trash',
                      'destroy',
                    ] as const"
                    :key="action"
                    link
                    :type="action === 'destroy' ? 'danger' : 'primary'"
                    :disabled="busy"
                    @click="start(q, action, entry)"
                    >{{ t(action) }}</ElButton
                  ></template
                >
              </td>
            </tr>
          </tbody>
        </table></ResourceList
      >
      <p v-else-if="listing">{{ t("empty") }}</p>
    </template>
    <TextEditor
      v-if="editing"
      :source="editing"
      @close="editing = undefined"
      @denied="denied"
      @saved="refresh"
    />
    <ElDialog
      :model-value="!!operation"
      :title="operation ? t(operation.action) : ''"
      width="540px"
      :show-close="!busy"
      :close-on-click-modal="false"
      :close-on-press-escape="!busy"
      @close="close"
    >
      <form v-if="operation" @submit.prevent="apply">
        <p class="target">
          {{ [operation.path, operation.relative].filter(Boolean).join("/") }}
        </p>
        <p v-if="chosenCopy">
          {{ t(chosenCopy.history ? "history" : "bin") }} ·
          {{ new Date(chosenCopy.created).toLocaleString(locale) }} ·
          {{ chosenCopy.size }} B
        </p>
        <template v-if="operation.action === 'permissions'">
          <label
            v-for="field in ['user', 'group', 'mode'] as const"
            :key="field"
            >{{
              t(
                field === "mode" ? "bits" : field === "user" ? "owner" : "team",
              )
            }}<ElInput
              v-model="operation[field]"
              :required="field === 'mode'"
              :placeholder="field === 'mode' ? '' : common('dir_keep')"
              :disabled="busy || !!preview"
          /></label>
          <ElCheckbox
            v-if="directory"
            v-model="recursive"
            :disabled="busy || !!preview"
            >{{ common("directory_recursive") }}</ElCheckbox
          >
          <label v-if="recursive"
            >{{ t("fileMode")
            }}<ElInput
              v-model="fileBits"
              required
              :disabled="busy || !!preview"
          /></label>
        </template>
        <template v-else-if="operation.action === 'retention'">
          <label
            >{{ t("days")
            }}<input
              v-model.number="operation.days"
              type="number"
              required
              min="1"
              max="3650"
              :disabled="busy || !!preview"
          /></label>
          <label
            >{{ t("versions")
            }}<input
              v-model.number="operation.versions"
              type="number"
              required
              min="1"
              max="1000"
              :disabled="busy || !!preview"
          /></label>
        </template>
        <p v-else-if="permanent" role="alert">
          {{ t("irreversible") }}
          <span v-if="preview?.archive && operation.action !== 'destroy'">{{
            t("selected", { count: preview.archive.selected })
          }}</span>
        </p>
        <p v-else-if="operation.action === 'restore'">{{ t("restoreHint") }}</p>
        <p v-else-if="operation.action === 'trash'">{{ t("trashHint") }}</p>
        <TransferFields
          v-else-if="transferring"
          v-model:root="operation.destinationRoot"
          v-model:destination="operation.destination"
          :roots="roots ?? []"
          :disabled="busy || !!preview"
          :moving="operation.action === 'relocate'"
        />
        <label v-else
          >{{ t(operation.action === "move" ? "destination" : "name")
          }}<ElInput
            v-model="operation.destination"
            required
            :disabled="busy || !!preview"
        /></label>
        <p v-if="preview?.next">
          {{ preview.source }} · {{ t("ids") }} {{ preview.next.uid }} /
          {{ preview.next.gid }} · {{ t("bits") }} {{ preview.next.mode }}
        </p>
        <template v-if="(recursive || permanent) && preview">
          <p v-if="recursive" role="alert">{{ common("dir_risk") }}</p>
          <p v-if="recursive && preview.summary">
            {{ common(preview.summary.root ? "dir_root" : "dir_noRoot") }} ·
            {{
              t("scope", {
                changed: preview.summary.changed,
                skipped: preview.summary.skipped,
              })
            }}
          </p>
          <label
            >{{ common("dir_confirm")
            }}<ElInput v-model="confirmPath" required :disabled="busy"
          /></label>
          <label
            >{{ common("dir_password")
            }}<ElInput
              v-model="password"
              type="password"
              autocomplete="current-password"
              required
              :disabled="busy"
          /></label>
        </template>
        <p v-if="error" role="alert">{{ t(error) }}</p>
        <p v-if="busy && transferring" role="status">{{ t("busy") }}</p>
        <ElButton :disabled="busy && !transferring" @click="cancelOperation">{{
          common("cancel")
        }}</ElButton>
        <ElButton
          native-type="submit"
          :type="permanent ? 'danger' : 'primary'"
          :loading="busy"
          >{{ t(preview ? "commit" : "review") }}</ElButton
        >
      </form>
    </ElDialog>
    <ElDialog
      :model-value="!!draft"
      :title="t(revoking ? 'revoke' : draft?.revision ? 'edit' : 'add')"
      width="540px"
      :show-close="!busy"
      :close-on-click-modal="false"
      :close-on-press-escape="!busy"
      @close="close"
    >
      <form v-if="draft" @submit.prevent="submit">
        <template v-if="revoking"
          ><strong>{{ draft.path }}</strong>
          <p>{{ t("remove") }}</p></template
        >
        <template v-else>
          <label
            v-for="field in [
              'path',
              'user',
              'group',
              'mode',
              'fileMode',
            ] as const"
            :key="field"
            >{{ t(field)
            }}<ElInput
              v-model="draft[field]"
              :aria-label="t(field)"
              required
              :disabled="
                busy || !!preview || (field === 'path' && !!draft.revision)
              "
          /></label>
          <p v-if="preview">
            {{ t("warn") }} {{ preview.source }} · {{ t("ids") }}
            {{ preview.next?.uid }} / {{ preview.next?.gid }}
          </p>
          <p v-else>{{ t("hint") }}</p>
        </template>
        <p v-if="error" role="alert">{{ t(error) }}</p>
        <ElButton :disabled="busy" @click="close">{{
          common("cancel")
        }}</ElButton>
        <ElButton
          :loading="busy"
          native-type="submit"
          :type="revoking ? 'danger' : 'primary'"
          >{{ t(revoking ? "revoke" : preview ? "save" : "preview") }}</ElButton
        >
      </form>
    </ElDialog>
  </section>
</template>
<style scoped>
header,
.root {
  display: flex;
  align-items: center;
  gap: 8px;
}
.root {
  padding: 14px 0;
  border-bottom: 1px solid var(--el-border-color);
}
.root div,
h1,
h3,
.target {
  flex: 1;
  overflow-wrap: anywhere;
}
input[type="number"] {
  color: var(--el-text-color-primary);
  background: var(--el-fill-color-blank);
  border: 1px solid var(--el-border-color);
  padding: 6px;
  margin-inline-start: 8px;
}
label {
  display: block;
  margin-bottom: 12px;
}
.files {
  overflow-wrap: anywhere;
}
header {
  margin-block: 12px;
  border-bottom: 1px solid var(--el-border-color);
}
.files > header:first-child {
  margin: 0;
  padding: 0;
  background: transparent;
  border: none;
}
h1 {
  font-size: 23px;
  margin: 0;
}
.directory-actions {
  display: inline-flex;
  margin-inline-end: 12px;
}
td:last-child {
  width: 33%;
}
td .el-button + .el-button {
  margin-inline-start: 0;
}
td:first-child {
  max-width: 300px;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
td .el-button {
  margin-inline-end: 10px;
  max-width: 100%;
  white-space: pre-wrap;
  height: auto;
  text-align: left;
}
</style>
