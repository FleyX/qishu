<script setup lang="ts">
import { computed } from "vue";
import { useRoute } from "vue-router";
import { useI18n } from "vue-i18n";
import { ElButton } from "element-plus";
import Snapshots from "./Snapshots.vue";
import Schedules from "./Schedules.vue";

defineProps<{ admin: boolean }>();
const { t } = useI18n();
const route = useRoute();
const policies = computed(() => route.query.view === "schedules");
</script>
<template>
  <nav :aria-label="t('snapshots')">
    <ElButton
      :aria-pressed="!policies"
      :type="!policies ? 'primary' : 'default'"
      @click="$router.push({ query: { ...route.query, view: undefined } })"
      >{{ t("snapshotList") }}</ElButton
    >
    <ElButton
      v-if="admin"
      :aria-pressed="policies"
      :type="policies ? 'primary' : 'default'"
      @click="$router.push({ query: { ...route.query, view: 'schedules' } })"
      >{{ t("schedules") }}</ElButton
    >
  </nav>
  <Snapshots v-if="!policies" :admin="admin" />
  <Schedules v-else-if="admin" :admin="admin" />
  <p v-else role="alert">{{ t("adminOnly") }}</p>
</template>
<style scoped>
nav {
  margin-bottom: var(--q-gap);
}
</style>
