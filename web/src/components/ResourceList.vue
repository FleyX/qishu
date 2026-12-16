<script lang="ts">
export type ListCriteria = {
  query?: string;
  filters?: Record<string, string>;
  sort?: string;
  page?: number;
};
</script>
<script setup lang="ts" generic="T">
import { computed, ref, inject, watch } from "vue";
import { ElButton, ElInput } from "element-plus";
import "element-plus/theme-chalk/el-input.css";
import { useI18n } from "vue-i18n";
import { listMessages } from "./listMessages";

const props = defineProps<{
  rows: readonly T[];
  searchTarget?: (row: T) => string;
  searchText: (row: T) => string;
  placeholder?: string;
  originalLabel?: string;
  filters?: readonly {
    key: string;
    label: string;
    options: readonly { value: string; label: string }[];
    matches: (row: T, value: string) => boolean;
  }[];
  matches?: (row: T, filters: Record<string, string>) => boolean;
  sorts?: readonly {
    key: string;
    label: string;
    compare: (a: T, b: T) => number;
  }[];
  pageSize?: number;
  pending?: boolean;
  error?: string;
  partial?: string;
}>();
const criteria = defineModel<ListCriteria>("criteria", { default: () => ({}) });
const { t: common } = useI18n({ useScope: "global" });
const { t } = useI18n({ messages: listMessages });
const keyword = ref<InstanceType<typeof ElInput>>();
const values = computed(() => criteria.value.filters ?? {});
function matchingRows(query?: string, conditions: Record<string, string> = {}) {
  const results = props.rows.filter(
    (row) =>
      (!query || props.searchText(row).toLowerCase().includes(query)) &&
      (!props.filters ||
        props.filters.every(
          (f) => !conditions[f.key] || f.matches(row, conditions[f.key]),
        )) &&
      (!props.matches || props.matches(row, conditions)),
  );
  const sort = props.sorts?.find((s) => s.key === criteria.value.sort);
  return sort ? results.sort(sort.compare) : results;
}
const matched = computed(() =>
  matchingRows(criteria.value.query?.trim().toLowerCase(), values.value),
);
const size = computed(() => Math.max(1, Math.floor(props.pageSize || 20)));
const pages = computed(() => Math.ceil(matched.value.length / size.value));
const page = computed(() =>
  Math.max(1, Math.min(pages.value, Math.floor(criteria.value.page || 1))),
);
const start = computed(() => (page.value - 1) * size.value);
const visible = computed(() =>
  matched.value.slice(start.value, start.value + size.value),
);
// 全局搜索只在当前页面允许显示的结果中定位，不把资源标识写入地址或偏好。
const target = inject<() => string>("searchTarget", () => "");
watch(
  () => {
    const key = target();
    if (!key || !props.searchTarget || props.pending || props.error) return;
    // 只在授权数据中的目标首次可用时定位，后续手动筛选不再受它影响。
    if (props.rows.some((row) => props.searchTarget!(row) === key)) return key;
  },
  (key) => {
    if (!key) return;
    const isTarget = (row: T) => props.searchTarget!(row) === key;
    const index = matched.value.findIndex(isTarget);
    if (index >= 0) {
      const next = Math.floor(index / size.value) + 1;
      if (next !== page.value) update({ page: next });
      return;
    }
    const unfiltered = matchingRows().findIndex(isTarget);
    if (unfiltered >= 0)
      criteria.value = {
        sort: criteria.value.sort,
        page: Math.floor(unfiltered / size.value) + 1,
      };
  },
  { immediate: true },
);
function update(change: ListCriteria) {
  criteria.value = { ...criteria.value, page: 1, ...change };
}
function setFilter(key: string, value: string) {
  update({ filters: { ...values.value, [key]: value } });
}
function reset() {
  criteria.value = {};
  keyword.value?.focus();
}
</script>
<template>
  <div class="resource-list">
    <slot name="actions" />
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-else-if="pending" role="status">{{ common("fetching") }}</p>
    <template v-else>
      <p v-if="partial" role="alert" class="partial">
        {{ t("partial") }} · {{ partial }}
      </p>
      <p v-if="!rows.length" role="status">
        {{ partial ? t("noneAvailable") : common("empty") }}
      </p>
      <template v-else>
        <div class="conditions" role="search" :aria-label="t('search')">
          <label class="keyword"
            >{{ t("keyword") }}
            <ElInput
              ref="keyword"
              type="search"
              autocomplete="off"
              :placeholder="placeholder || t('search')"
              :model-value="criteria.query || ''"
              @update:model-value="update({ query: $event })"
            />
          </label>
          <label v-for="filter in filters" :key="filter.key"
            >{{ filter.label }}
            <select
              :value="criteria.filters?.[filter.key] || ''"
              @change="
                setFilter(
                  filter.key,
                  ($event.target as HTMLSelectElement).value,
                )
              "
            >
              <option value="">{{ t("all") }}</option>
              <option
                v-for="option in filter.options"
                :key="option.value"
                :value="option.value"
              >
                {{ option.label }}
              </option>
            </select>
          </label>
          <slot
            name="conditions"
            :values="criteria.filters ?? {}"
            :set-filter="setFilter"
          />
          <label v-if="sorts?.length"
            >{{ t("sortBy") }}
            <select
              :value="criteria.sort || ''"
              @change="
                update({ sort: ($event.target as HTMLSelectElement).value })
              "
            >
              <option value="">{{ originalLabel || t("original") }}</option>
              <option v-for="sort in sorts" :key="sort.key" :value="sort.key">
                {{ sort.label }}
              </option>
            </select>
          </label>
          <ElButton @click="reset">{{ t("resetList") }}</ElButton>
        </div>
        <div class="summary">
          <span role="status"
            >{{ t("matched") }} <b>{{ matched.length }}</b> / {{ rows.length }}
            <template v-if="pages > 1">
              · {{ start + 1 }}–{{ start + visible.length }}</template
            >
          </span>
          <div v-if="pages > 1" class="pager">
            <ElButton
              :disabled="page === 1"
              @click="update({ page: page - 1 })"
              >{{ t("previousPage") }}</ElButton
            >
            <select
              :aria-label="t('pageNumber')"
              :value="page"
              @change="
                update({
                  page: Number(($event.target as HTMLSelectElement).value),
                })
              "
            >
              <option v-for="n in pages" :key="n" :value="n">
                {{ n }} / {{ pages }}
              </option>
            </select>
            <ElButton
              :disabled="page === pages"
              @click="update({ page: page + 1 })"
              >{{ t("nextPage") }}</ElButton
            >
          </div>
        </div>
        <slot v-if="matched.length" :rows="visible" />
        <p v-else role="status">{{ t("noMatches") }}</p>
      </template>
    </template>
  </div>
</template>
<style scoped>
.resource-list {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: var(--q-gap);
}
p {
  margin: 0;
  overflow-wrap: anywhere;
}
[role="alert"] {
  color: var(--el-color-danger);
}
.partial {
  color: var(--el-color-warning);
}
.conditions,
.summary,
.pager {
  display: flex;
  gap: 12px;
  align-items: center;
  flex-wrap: wrap;
}
.summary {
  justify-content: space-between;
}
.conditions {
  --el-component-size: 37px;
  align-items: end;
}
.conditions :deep(label) {
  display: grid;
  gap: 4px;
  min-width: 128px;
  max-width: 100%;
  font-size: 13px;
  color: var(--el-text-color-regular);
}
.conditions .keyword {
  flex: 1 1 225px;
  max-width: 420px;
}
select {
  font: inherit;
  font-size: 14px;
  color: var(--el-text-color-primary);
  border: 1px solid var(--el-border-color);
  border-radius: var(--el-border-radius-base);
  background: var(--el-bg-color);
  padding: 0 12px;
  height: var(--el-component-size);
  min-width: 0;
}
</style>
