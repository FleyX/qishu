<script setup lang="ts">
import { computed, ref } from "vue";
import { ElButton } from "element-plus";
import { useI18n } from "vue-i18n";
import type { paths } from "../../openapi";
import ResourceList from "../../components/ResourceList.vue";
import SmbShares from "./SmbShares.vue";
import Exports from "./Exports.vue";
import { messages } from "./messages";
type Result =
  paths["/api/shares"]["post"]["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ data: Result; disabled: boolean }>();
defineEmits<{ complete: [notice: string]; refresh: [] }>();
const { t } = useI18n({ messages });
const { t: common } = useI18n({ useScope: "global" });
const smb = ref<InstanceType<typeof SmbShares>>();
const nfs = ref<InstanceType<typeof Exports>>();
const rows = computed(() => {
  const d = props.data;
  return [
    ...(d.smb?.state === "managed" ? (d.shares ?? []) : []).map((s) => ({
      protocol: "SMB" as const,
      target: s.name,
      item: s,
      service: d.smb!.service,
      write: !s.readOnly,
      access: [s.readers, s.writers, s.comment].join(" "),
    })),
    ...(d.nfs?.state === "managed" && d.exportRevision
      ? (d.exports ?? [])
      : []
    ).map((e) => ({
      protocol: "NFS" as const,
      target: e.path,
      item: e,
      service: d.nfs!.service,
      write: e.clients.some((c) => c.writable),
      access: e.clients.map((c) => c.address).join(" "),
    })),
  ];
});
</script>
<template>
  <p v-if="rows.length">{{ t("managedBoundary") }}</p>
  <div class="q-grid">
    <SmbShares
      ref="smb"
      v-if="!disabled && data.smb?.state === 'managed'"
      :data="data"
      @complete="$emit('complete', $event)"
    />
    <Exports
      ref="nfs"
      :data="data"
      :disabled="disabled"
      @refresh="$emit('refresh')"
    />
  </div>
  <ResourceList
    v-if="rows.length && !disabled"
    :rows="rows"
    :search-target="(r) => r.target"
    :search-text="(r) => [r.target, r.item.path, r.access].join(' ')"
    :placeholder="t('lookup')"
    :filters="[
      {
        key: 'protocol',
        label: t('protocol'),
        options: ['SMB', 'NFS'].map((value) => ({ label: value, value })),
        matches: (r, v) => r.protocol === v,
      },
      {
        key: 'access',
        label: t('access'),
        options: [
          { value: 'ro', label: t('readOnly') },
          { value: 'rw', label: t('hasWriter') },
        ],
        matches: (r, v) => r.write === (v === 'rw'),
      },
      {
        key: 'service',
        label: t('service'),
        options: [...new Set(rows.map((r) => r.service))].map((value) => ({
          value,
          label: t(value),
        })),
        matches: (r, v) => r.service === v,
      },
    ]"
    v-slot="{ rows: visible }"
  >
    <table class="q-table">
      <thead>
        <tr>
          <th
            v-for="key in [
              'managedName',
              'path',
              'access',
              'service',
              'manage',
            ]"
            :key="key"
          >
            {{ t(key) }}
          </th>
        </tr>
      </thead>
      <tbody>
        <tr
          v-for="r in visible"
          :key="r.protocol + r.target"
          :data-search-target="r.target"
        >
          <td>
            <strong
              >{{ r.protocol }}
              {{ r.protocol === "SMB" ? r.target : "" }}</strong
            >
            <template v-if="r.protocol === 'SMB'"
              ><div>{{ r.item.comment }}</div>
              {{ t(r.item.browseable ? "browseable" : "hidden") }}
              <div v-if="r.item.shadow">
                {{ t("shadow") }} · {{ r.item.shadow }}
              </div></template
            >
          </td>
          <td>
            <bdi>{{ r.item.path }}</bdi>
          </td>
          <td>
            <template v-if="r.protocol === 'SMB'"
              >{{ t("readers") }} · {{ r.item.readers || "—" }}<br />{{
                t("writers")
              }}
              · {{ r.item.writers || "—" }}</template
            >
            <template v-else
              ><div v-for="c in r.item.clients" :key="c.address">
                {{ c.address }} · {{ c.writable ? "rw" : "ro" }} ·
                {{ c.async ? "async" : "sync" }} ·
                {{ c.noRootSquash ? "no_root_squash" : "root_squash" }}
              </div></template
            >
          </td>
          <td>{{ t(r.service) }}</td>
          <td>
            <template v-if="r.protocol === 'SMB'">
              <template v-if="r.service === 'active' && data.shareRevision">
                <ElButton
                  link
                  type="primary"
                  :disabled="smb?.busy"
                  @click="smb?.open('shareUpdate', r.item)"
                  >{{ common("shareUpdate") }}</ElButton
                >
                <ElButton
                  link
                  type="danger"
                  :disabled="smb?.busy"
                  @click="smb?.open('shareDelete', r.item)"
                  >{{ common("shareDelete") }}</ElButton
                ></template
              >
              <template v-else>{{ t("unavailable") }}</template> </template
            ><template v-else>
              <ElButton
                link
                type="primary"
                :disabled="nfs?.busy"
                @click="nfs?.start('exportUpdate', r.item)"
                >{{ common("exportUpdate") }}</ElButton
              >
              <ElButton
                link
                type="danger"
                :disabled="nfs?.busy"
                @click="nfs?.start('exportDelete', r.item)"
                >{{ common("exportDelete") }}</ElButton
              >
            </template>
          </td>
        </tr>
      </tbody>
    </table>
  </ResourceList>
</template>
<style scoped>
.q-grid {
  margin-block: var(--q-gap);
}
.el-button {
  display: flex;
  margin: 0;
  white-space: normal;
  text-align: start;
}
td:last-child {
  width: 18%;
}
td:nth-child(3) {
  width: 28%;
}
</style>
