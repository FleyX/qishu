<script setup lang="ts">
import { computed, ref, onBeforeUnmount } from "vue";
import { useI18n } from "vue-i18n";
import { request } from "../../api";
import { message } from "../auth/session";
import type { paths } from "../../openapi";
import CreatePool from "../disks/CreatePool.vue";
import ExpandPool from "../disks/ExpandPool.vue";
import { useCapacity } from "./capacity";
type Inventory =
  paths["/api/disks"]["get"]["responses"][200]["content"]["application/json"]["data"];
defineProps<{ name?: string }>();
const emit = defineEmits<{ refresh: [] }>();
const { t } = useI18n();
const capacity = useCapacity();
const items = ref<Inventory["items"]>();
const notice = ref("");
const editor = ref<{ busy: boolean }>();
defineExpose({ busy: computed(() => !!editor.value?.busy) });
const controller = new AbortController();
onBeforeUnmount(() => controller.abort());
async function load() {
  try {
    const list = await request<Inventory>("disks", {
      signal: controller.signal,
    });
    if (
      list.mode !== "native" ||
      list.partial !== false ||
      !Array.isArray(list.items)
    )
      notice.value = "diskPartial";
    else items.value = list.items;
  } catch (e) {
    notice.value = message(e);
  }
}
void load();
</script>
<template>
  <p v-if="notice" role="alert">{{ t(notice) }}</p>
  <p v-else-if="!items" role="status">{{ t("fetching") }}</p>
  <ExpandPool
    v-else-if="name"
    ref="editor"
    :name="name"
    :items="items"
    :capacity="capacity"
    @refresh="emit('refresh')"
  />
  <CreatePool
    v-else
    ref="editor"
    :items="items"
    :capacity="capacity"
    @refresh="emit('refresh')"
  />
</template>
