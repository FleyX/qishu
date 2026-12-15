<script setup lang="ts">
import { ref, onBeforeUnmount } from "vue";
import { useI18n } from "vue-i18n";
import {
  ElButton,
  ElCheckbox,
  ElInput,
  ElSelect,
  ElOption,
} from "element-plus";
import "element-plus/theme-chalk/el-select.css";
import "element-plus/theme-chalk/el-option.css";
import { request, ApiError } from "../../api";
import { write, message } from "../auth/session";
import type { paths } from "../../openapi";
import { messages } from "./messages";
type Endpoint = paths["/api/directories"]["post"];
type Query = Endpoint["requestBody"]["content"]["application/json"];
type Result = Endpoint["responses"][200]["content"]["application/json"]["data"];
const props = defineProps<{ directory: Query; identity: string }>();
const emit = defineEmits<{ lost: [reason: string] }>();
const { t, locale } = useI18n({ messages });
const { t: common } = useI18n({ useScope: "global" });
const open = ref(false),
  busy = ref(false),
  wake = ref(false),
  error = ref(""),
  result = ref<Result>();
const name = ref(""),
  kind = ref<NonNullable<Query["filter"]>["kind"] | "">("");
const limits = ref({ minSize: "", maxSize: "", from: "", until: "" });
let controller: AbortController | undefined;
function clear() {
  controller?.abort();
  busy.value = false;
  wake.value = false;
  error.value = "";
  result.value = undefined;
}
onBeforeUnmount(clear);
async function search() {
  if (busy.value || !wake.value) return;
  clear();
  const { minSize, maxSize, from, until } = limits.value;
  const filter: Query["filter"] = {
    name: name.value,
    kind: kind.value || undefined,
    minSize: minSize === "" ? undefined : Number(minSize),
    maxSize: maxSize === "" ? undefined : Number(maxSize),
    from: from ? Date.parse(from) : undefined,
    until: until ? Date.parse(until) + 59999 : undefined,
  };
  if (
    [filter.minSize, filter.maxSize, filter.from, filter.until].some(
      (v) => v !== undefined && !Number.isSafeInteger(v),
    ) ||
    (filter.minSize ?? 0) > (filter.maxSize ?? Infinity) ||
    (filter.from ?? -Infinity) > (filter.until ?? Infinity)
  ) {
    error.value = "badFilter";
    return;
  }
  const { path, revision, relative } = props.directory;
  const q: Query = {
    action: "search",
    path,
    revision,
    relative,
    identity: props.identity,
    filter,
    confirmed: true,
  };
  const { signal } = (controller = new AbortController());
  busy.value = true;
  try {
    const init = await write(q);
    if (signal.aborted) return;
    const data = await request<Result>("directories", { ...init, signal });
    if (signal.aborted) return;
    if (data.code === "ok") result.value = data;
    else error.value = "searchFailed";
  } catch (e) {
    if (signal.aborted) return;
    if (!(e instanceof ApiError) || [0, 401, 403].includes(e.status))
      emit("lost", message(e));
    else error.value = e.status === 400 ? "badFilter" : "searchFailed";
  } finally {
    if (!signal.aborted) busy.value = false;
  }
}
</script>
<template>
  <ElButton
    :aria-expanded="open"
    @click="
      clear();
      open = !open;
    "
    >{{ t(open ? "closeSearch" : "search") }}</ElButton
  >
  <form v-if="open" class="search" @submit.prevent="search">
    <div class="filters">
      <label
        >{{ t("contains")
        }}<ElInput v-model="name" :disabled="busy" @input="clear"
      /></label>
      <label
        >{{ t("kind")
        }}<ElSelect v-model="kind" :disabled="busy" @change="clear"
          ><ElOption
            v-for="k in ['', 'file', 'directory', 'link', 'special']"
            :key="k"
            :label="t(k || 'allKinds')"
            :value="k" /></ElSelect
      ></label>
      <label v-for="k in ['minSize', 'maxSize'] as const" :key="k"
        >{{ t(k)
        }}<ElInput
          v-model="limits[k]"
          type="number"
          min="0"
          step="1"
          :disabled="busy"
          @input="clear"
      /></label>
      <label v-for="k in ['from', 'until'] as const" :key="k"
        >{{ t(k)
        }}<ElInput
          v-model="limits[k]"
          type="datetime-local"
          :disabled="busy"
          @input="clear"
      /></label>
    </div>
    <ElCheckbox v-model="wake" :disabled="busy">{{ t("wake") }}</ElCheckbox>
    <div>
      <ElButton type="primary" native-type="submit" :disabled="!wake || busy">{{
        t("runSearch")
      }}</ElButton>
      <ElButton v-if="busy" @click="clear">{{ common("cancel") }}</ElButton>
    </div>
    <p v-if="busy" role="status">{{ t("searching") }}</p>
    <p v-if="error" role="alert">{{ t(error) }}</p>
    <template v-if="result">
      <p role="status">
        {{
          t(
            result.more
              ? "limited"
              : result.entries?.length
                ? "matches"
                : "noMatches",
            { count: result.entries?.length ?? 0 },
          )
        }}
      </p>
      <table v-if="result.entries?.length">
        <thead>
          <tr>
            <th
              v-for="k in ['relativePath', 'kind', 'size', 'modified']"
              :key="k"
            >
              {{ t(k) }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="item in result.entries" :key="item.name">
            <td>
              <bdi>{{ item.name }}</bdi>
            </td>
            <td>{{ t(item.kind) }}</td>
            <td>{{ item.size }}</td>
            <td>{{ new Date(item.modified).toLocaleString(locale) }}</td>
          </tr>
        </tbody>
      </table>
    </template>
  </form>
</template>
<style scoped>
.search {
  padding: 16px 0;
  border-bottom: 1px solid var(--el-border-color);
}
.filters {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
  max-width: 760px;
}
table {
  width: 100%;
  border-collapse: collapse;
}
th,
td {
  text-align: left;
  padding: 8px;
  border-bottom: 1px solid var(--el-border-color-lighter);
}
td:first-child {
  max-width: 300px;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
</style>
