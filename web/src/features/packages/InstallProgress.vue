<script setup lang="ts">
import { useQuery } from "@tanstack/vue-query";
import { useI18n } from "vue-i18n";
import { request, ApiError } from "../../api";
import { computed, watch } from "vue";
import { useInstallationTracking, type PackageState } from "./installation";
const { t } = useI18n();
const props = defineProps<{ onPage: boolean }>();
const track = useInstallationTracking();
const { data, error } = useQuery({
  queryKey: ["packages"],
  queryFn: ({ signal }) => request<PackageState>("packages", { signal }),
  enabled: computed(() => !props.onPage),
  retry: false,
  gcTime: 0,
  refetchInterval: (q) =>
    !q.state.error ||
    (q.state.error instanceof ApiError && !q.state.error.status)
      ? 1500
      : false,
  refetchOnMount: "always",
});
watch(data, (state) => {
  if (state) track(state);
});
</script>
<template>
  <RouterLink v-if="!error && data" to="/packages">
    <small
      >{{ t("installLatest") }} ·
      {{
        t(
          data?.upgrade?.code === "running" && data.upgrade.reason
            ? "reason_" + data.upgrade.reason
            : "upgrade_running",
        )
      }}</small
    >
  </RouterLink>
</template>
