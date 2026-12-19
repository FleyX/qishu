<script setup lang="ts">
import EditSurface from "../../components/EditSurface.vue";
import { ref, watch, nextTick } from "vue";
import { ElButton, ElInput } from "element-plus";
import "element-plus/theme-chalk/el-input.css";
import { useI18n } from "vue-i18n";
import { useQueryClient } from "@tanstack/vue-query";
import { ApiError, request } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
type Endpoint = paths["/api/mounts"]["post"];
type Query = Endpoint["requestBody"]["content"]["application/json"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
type Volume = NonNullable<Result["items"]>[number];
const props = defineProps<{ readonly?: boolean }>();
const { t } = useI18n();
const client = useQueryClient();
const rows = ref<Result["items"]>(null),
  pending = ref<Query>(),
  busy = ref(false),
  notice = ref(""),
  target = ref("");
const trigger = ref<HTMLElement>();
const review = ref<HTMLElement>();
watch(
  () => props.readonly,
  () => {
    cancel();
  },
);
const draft = ref<Query>();
function cancel() {
  draft.value = undefined;
  pending.value = undefined;
  target.value = "";
  notice.value = "";
}
function preview(v: Volume, action: Query["action"]) {
  if (document.activeElement instanceof HTMLElement)
    trigger.value = document.activeElement;
  cancel();
  if (!v.target && !v.current) {
    draft.value = { device: v.device, path: "", action };
    return;
  }
  void run({
    device: v.device,
    path: v.target || v.current,
    action,
  });
}
async function run(q: Query) {
  if (busy.value || (props.readonly && q.action !== "list")) return;
  busy.value = true;
  notice.value = "";
  pending.value = undefined;
  target.value = q.action === "list" ? "" : q.device + " " + q.path;
  try {
    const result = await request<Result>("mounts", await write(q));
    rows.value = result.items;
    if (result.code !== "ok") notice.value = "fs_" + result.code;
    else if (q.action !== "list") {
      if (q.confirmed) notice.value = "controlDone";
      else if (
        result.version &&
        !props.readonly &&
        rows.value?.some((v) => v.device === q.device && v.writable)
      )
        pending.value = { ...q, version: result.version, confirmed: true };
      else notice.value = "fs_unknown";
    }
  } catch (e) {
    if (e instanceof ApiError && e.mounts) {
      rows.value = e.mounts.items;
      notice.value = "fs_" + e.mounts.code;
    } else {
      rows.value = null;
      notice.value = q.confirmed ? "fs_unknown" : message(e);
    }
  } finally {
    draft.value = undefined;
    busy.value = false;
    await nextTick();
    review.value?.focus();
    if (q.confirmed) void client.invalidateQueries({ queryKey: ["disks"] });
  }
}
</script>
<template>
  <section class="mounts" :aria-busy="busy">
    <el-button :loading="busy" @click="run({ action: 'list' })">{{
      t("fs_list")
    }}</el-button>
    <p v-if="notice" role="status">{{ target }} {{ t(notice) }}</p>
    <EditSurface
      :return-to="trigger"
      v-if="!readonly && (draft || pending)"
      :title="t('fs_' + (pending || draft)?.action)"
      :busy="busy"
      @cancel="cancel"
    >
      <form v-if="draft && !pending" @submit.prevent="run(draft)">
        <label
          >{{ draft.device }} · {{ t("fs_path")
          }}<ElInput v-model="draft.path" :disabled="busy" required
        /></label>
        <ElButton :disabled="busy" @click="cancel">{{ t("cancel") }}</ElButton>
        <ElButton
          native-type="submit"
          :disabled="!draft.path"
          :loading="busy"
          >{{ t("li_preview") }}</ElButton
        >
      </form>
      <div
        v-if="pending"
        role="alert"
        class="review"
        ref="review"
        tabindex="-1"
      >
        <p>
          {{ t("fs_" + pending.action) }} · {{ target }} ·
          {{
            rows?.find((v) => v.device === pending?.device)?.fingerprint ||
            t("unknown")
          }}
          ·
          {{
            t(
              pending.action === "unmount"
                ? "fs_interrupt"
                : pending.action === "mount"
                  ? "fs_wake"
                  : "fs_next",
            )
          }}
        </p>
        <el-button @click="cancel">{{ t("cancel") }}</el-button>
        <el-button type="primary" @click="run(pending)">{{
          t("confirm")
        }}</el-button>
      </div> </EditSurface
    ><template v-if="rows">
      <p v-if="!rows.length">{{ t("fs_empty") }}</p>
      <p v-else>{{ t("fs_hint") }}</p>
      <div class="volumes">
        <article v-for="v in rows" :key="v.device">
          <strong>{{ v.device }} · {{ v.type }}</strong>
          <p>
            {{ t("fs_current") }} · {{ v.current || t("fs_none") }}　{{
              t("fs_boot")
            }}
            · {{ t("fs_" + v.boot) }} {{ v.target }}
          </p>
          <div class="actions" v-if="v.writable && !readonly">
            <el-button
              v-for="action in [
                v.current ? 'unmount' : 'mount',
                v.boot === 'owned' ? 'disable' : 'enable',
              ] as const"
              :key="action"
              :disabled="
                busy || !!pending || (action === 'enable' && !!v.current)
              "
              @click="preview(v, action)"
              >{{ t("fs_" + action) }}</el-button
            >
          </div>
          <span v-else>{{ t("fs_readonly") }}</span>
        </article>
      </div>
    </template>
  </section>
</template>
<style scoped>
.mounts {
  margin-block: var(--q-gap);
}
.review {
  margin-top: 12px;
  max-width: 710px;
  border-inline-start: 3px solid var(--el-color-warning);
  padding-inline-start: 12px;
}
article {
  display: grid;
  grid-template-columns: minmax(150px, 1fr) minmax(200px, 2fr) auto;
  align-items: center;
  gap: 12px;
}
article p {
  margin: 0;
}
article .actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  justify-content: flex-end;
}

.review {
  overflow-wrap: anywhere;
}
.volumes {
  max-height: 55vh;
  overflow: auto;
  overflow-wrap: anywhere;
}
article {
  padding: 12px 0;
  border-bottom: 1px solid var(--el-border-color);
}
.el-input {
  max-width: 260px;
  margin-right: 12px;
}
</style>
