<script setup lang="ts">
import { ref } from "vue";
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
const { t } = useI18n();
const client = useQueryClient();
const rows = ref<Result["items"]>(null),
  pending = ref<Query>(),
  busy = ref(false),
  notice = ref(""),
  target = ref("");
const drafts = ref<Record<string, string>>({});
function preview(v: Volume, action: Query["action"]) {
  void run({
    device: v.device,
    path: v.target || v.current || drafts.value[v.device] || "",
    action,
  });
}
async function run(q: Query) {
  if (busy.value) return;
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
      else if (result.version)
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
    busy.value = false;
    if (q.confirmed) void client.invalidateQueries({ queryKey: ["disks"] });
  }
}
</script>
<template>
  <section :aria-busy="busy">
    <el-button :loading="busy" @click="run({ action: 'list' })">{{
      t("fs_list")
    }}</el-button>
    <p v-if="notice" role="status">{{ target }} {{ t(notice) }}</p>
    <div v-if="pending" role="alert" class="review">
      <p>
        {{ t("fs_" + pending.action) }} · {{ target }} ·
        {{ rows?.find((v) => v.device === pending?.device)?.fingerprint }} ·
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
      <el-button @click="pending = undefined">{{ t("cancel") }}</el-button>
      <el-button type="primary" @click="run(pending)">{{
        t("confirm")
      }}</el-button>
    </div>
    <template v-if="rows">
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
          <template v-if="v.writable">
            <el-input
              v-if="!v.target && !v.current"
              v-model="drafts[v.device]"
              :disabled="busy || !!pending"
              :aria-label="v.device + ' ' + t('fs_path')"
              :placeholder="t('fs_path')"
            />
            <el-button
              v-for="action in [
                v.current ? 'unmount' : 'mount',
                v.boot === 'owned' ? 'disable' : 'enable',
              ] as const"
              :key="action"
              :disabled="
                busy ||
                !!pending ||
                (action === 'enable' && !!v.current) ||
                !(v.current || v.target || drafts[v.device])
              "
              @click="preview(v, action)"
              >{{ t("fs_" + action) }}</el-button
            >
          </template>
          <span v-else>{{ t("fs_readonly") }}</span>
        </article>
      </div>
    </template>
  </section>
</template>
<style scoped>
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
