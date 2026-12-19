<script setup lang="ts">
import { useQuery } from "@tanstack/vue-query";
import { useI18n } from "vue-i18n";
import { watch } from "vue";
import { ApiError, request } from "../../api";
import type { paths } from "../../openapi";
type History =
  paths["/api/tasks/history"]["get"]["responses"][200]["content"]["application/json"]["data"];
const { name } = defineProps<{ name: string }>();
const { t } = useI18n();
const { data, error, isPending } = useQuery<History>({
  queryKey: ["taskHistory", name],
  retry: false,
  gcTime: 0,
  refetchInterval: (q) => (q.state.error ? false : 15000),
  queryFn: ({ signal }) =>
    request<History>("tasks/history?" + new URLSearchParams({ timer: name }), {
      signal,
    }),
});
const emit = defineEmits<{ denied: [] }>();
watch(
  error,
  (e) => {
    if (e instanceof ApiError && [401, 403].includes(e.status)) emit("denied");
  },
  { immediate: true },
);
</script>
<template>
  <div>
    {{ t("runHistory") }} ·
    {{
      isPending
        ? t("fetching")
        : error
          ? t("ioFailed")
          : data?.items[0]
            ? t(
                data.items[0].result === "stopped"
                  ? "runStopped"
                  : data.items[0].result,
              )
            : "—"
    }}
    <span v-if="data?.partial" role="alert">{{ t("taskPartial") }}</span>
  </div>
</template>
