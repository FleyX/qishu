<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type { paths } from "../../openapi";
import { messages } from "./messages";
type Result =
  paths["/api/shares"]["post"]["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{
  data: Result;
  path?: string;
  peer?: "smb" | "nfs";
}>();
const { t } = useI18n({ messages });
const verified = computed(() => {
  const keys = props.peer ? [props.peer] : (["smb", "nfs"] as const);
  return keys.every((key) => {
    const s = props.data[key];
    return (
      s?.service === "active" &&
      (s.state === "ready" ||
        (s.state === "managed" &&
          (key === "smb"
            ? props.data.shareRevision
            : props.data.exportRevision)))
    );
  });
});
const rows = computed(() => {
  const { data, path, peer } = props;
  const candidates = path ? [path] : (data.exports?.map((e) => e.path) ?? []);
  return candidates
    .map((dir) => ({
      dir,
      shares:
        peer === "nfs"
          ? []
          : (data.shares?.filter((s) => s.path === dir) ?? []),
      clients:
        peer === "smb"
          ? []
          : (data.exports?.find((e) => e.path === dir)?.clients ?? []),
    }))
    .filter(
      (row) =>
        (peer === "nfs" || row.shares.length) &&
        (peer === "smb" || row.clients.length),
    );
});
</script>
<template>
  <section class="dual">
    <h3 v-if="!peer">{{ t("dualTitle") }}</h3>
    <p v-if="!verified" role="status">{{ t("dualUnknown") }}</p>
    <p v-else-if="!rows.length && !peer">{{ t("dualEmpty") }}</p>
    <template v-else-if="rows.length">
      <p>{{ t("dualRisk") }}</p>
      <details v-for="row in rows" :key="row.dir" :open="!!peer">
        <summary>
          {{ row.dir }} ·
          {{
            peer
              ? t("dualPeer", { protocol: peer.toUpperCase() })
              : row.shares.map((s) => s.name).join(", ")
          }}
        </summary>
        <ul>
          <li v-for="s in row.shares" :key="s.name">
            SMB · {{ s.name }} · {{ t("readers") }} {{ s.readers || "—" }} ·
            {{ t("writers") }} {{ s.writers || "—" }} ·
            {{
              s.inherit
                ? t("inherit")
                : t("createMask") +
                  " " +
                  s.createMask +
                  " · " +
                  t("directoryMask") +
                  " " +
                  s.directoryMask
            }}
          </li>
          <li v-for="c in row.clients" :key="c.address">
            NFS · {{ c.address }} · {{ c.writable ? "rw" : "ro" }} ·
            {{ c.async ? "async" : "sync" }} ·
            {{ c.noRootSquash ? "no_root_squash" : "root_squash" }}
          </li>
        </ul>
      </details>
    </template>
  </section>
</template>
<style scoped>
.dual {
  overflow-wrap: anywhere;
}
summary {
  cursor: pointer;
  color: var(--el-text-color-primary);
  padding-block: 6px;
}
summary:focus-visible {
  outline: 2px solid currentColor;
  outline-offset: -2px;
}
details[open] ul {
  max-height: 24vh;
  overflow: auto;
}
</style>
