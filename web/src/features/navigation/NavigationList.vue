<script setup lang="ts">
import { computed } from "vue";
import type { paths } from "../../openapi";
import ResourceList from "../../components/ResourceList.vue";
import { useI18n } from "vue-i18n";
type Entry =
  paths["/api/navigation"]["get"]["responses"][200]["content"]["application/json"]["data"]["links"][number];
const props = defineProps<{ links: Entry[]; favorites?: boolean }>();
const { t } = useI18n();
const favoritesOnly = computed(() => props.links.filter((x) => x.favorite));
const filters = computed(() => [
  {
    key: "group",
    label: t("navGroup"),
    options: Array.from(new Set(props.links.map((x) => x.link.group))).map(
      (group) => ({ label: group || t("navOther"), value: "g" + group }),
    ),
    matches: (x: Entry, value: string) => "g" + x.link.group === value,
  },
]);
</script>
<template>
  <template v-if="favorites"
    ><slot v-if="favoritesOnly.length" :rows="favoritesOnly" />
    <p v-else>{{ t("navEmpty") }}</p></template
  >
  <ResourceList
    v-else
    :rows="links"
    :filters="filters"
    :search-target="(x) => x.id"
    :search-text="
      (x) => [x.link.name, x.link.description, x.link.group].join(' ')
    "
    v-slot="{ rows }"
    ><slot :rows="rows"
  /></ResourceList>
</template>
