<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, shallowRef, watch } from "vue";
import { useQueryClient } from "@tanstack/vue-query";
import { useRouter } from "vue-router";
import { useI18n } from "vue-i18n";
import { ElButton, ElDialog, ElInput } from "element-plus";
import { Search } from "@element-plus/icons-vue";
import "element-plus/theme-chalk/el-dialog.css";
import "element-plus/theme-chalk/el-overlay.css";
import "element-plus/theme-chalk/el-input.css";
import { request, ApiError } from "../../api";
import { pages, sources, match, type Hit, type User } from "./catalog";

const props = defineProps<{ user: User }>();
const emit = defineEmits<{ service: [string]; target: [string] }>();
const { t } = useI18n({ useScope: "global" });
const client = useQueryClient(),
  router = useRouter();
const open = ref(false),
  query = ref(""),
  selected = ref(0),
  loading = ref(false),
  checking = ref(false);
const input = ref<InstanceType<typeof ElInput>>();
const hits = shallowRef<Hit[]>([]),
  missing = ref<string[]>([]),
  error = ref("");
const aliases: Record<string, string> = {
  pools: "searchPool",
  linuxUsers: "searchAccount",
  shares: "searchShare",
};
const terms = computed(() => {
  const labels = new Map<string, string[]>();
  return hits.value.map((hit) => {
    const key = hit.key ?? hit.category;
    if (!labels.has(key)) {
      const keys = aliases[key] ? [key, aliases[key]] : [key];
      labels.set(key, [
        key,
        hit.category,
        ...keys.flatMap((k) =>
          ["zh-CN", "en"].map((lang) => t(k, {}, { locale: lang })),
        ),
      ]);
    }
    return { hit, keywords: [hit.name ?? "", ...labels.get(key)!] };
  });
});
const results = computed(() => {
  if (!query.value.trim())
    return terms.value.filter(({ hit }) => !hit.name && !hit.key);
  return terms.value
    .map(({ hit, keywords }) => ({ hit, score: match(query.value, keywords) }))
    .filter((row) => row.score)
    .sort((a, b) => b.score - a.score);
});
watch(query, () => {
  selected.value = 0;
  document.getElementById("search-options")?.scrollTo?.(0, 0);
});
let controller: AbortController | undefined;
function reset() {
  controller?.abort();
  hits.value = [];
  missing.value = [];
  error.value = query.value = "";
  selected.value = 0;
  loading.value = checking.value = false;
}
function fail(signal: AbortSignal, e: unknown) {
  if (signal.aborted) return;
  reset();
  if (e instanceof ApiError && e.status === 401)
    client.setQueryData(["session"], null);
  else
    error.value =
      e instanceof ApiError && e.status === 403 ? "forbidden" : "searchFailed";
}
async function verify(signal: AbortSignal) {
  const current = await request<User>("session?observe=true", { signal });
  if (signal.aborted) return false;
  if (!current?.username || !["reader", "admin"].includes(current.role))
    throw new Error();
  if (
    current.username !== props.user.username ||
    current.role !== props.user.role
  ) {
    reset();
    client.setQueryData(["session"], current);
    return false;
  }
  return true;
}
async function start() {
  destination = undefined;
  stopFocus();
  reset();
  open.value = true;
  loading.value = true;
  controller = new AbortController();
  const { signal } = controller;
  const admin = props.user.role === "admin";
  try {
    if (!(await verify(signal))) return;
    const all = await Promise.all(
      sources(admin, AbortSignal.any([signal, AbortSignal.timeout(12000)])).map(
        async (source) => {
          try {
            const data = await source.load();
            return { ...data, category: source.category };
          } catch (e) {
            if (e instanceof ApiError && [401, 403].includes(e.status)) throw e;
            return { category: source.category, hits: [], partial: true };
          }
        },
      ),
    );
    if (signal.aborted || !(await verify(signal))) return;
    missing.value = all.filter((s) => s.partial).map((s) => s.category);
    hits.value = [...pages(admin), ...all.flatMap((s) => s.hits)];
    loading.value = false;
  } catch (e) {
    fail(signal, e);
  }
}
let stopFocus = () => {};
function locate(hit: Hit) {
  stopFocus();
  if (!hit.target) return;
  if (hit.category === "services") emit("service", hit.target);
  emit("target", hit.target);
  const observer = new MutationObserver(find);
  const timer = setTimeout(() => {
    stopFocus();
  }, 10000);
  stopFocus = () => {
    observer.disconnect();
    clearTimeout(timer);
    emit("service", "");
    emit("target", "");
  };
  function find() {
    if (router.currentRoute.value.path !== hit.path) return stopFocus();
    const row = Array.from(
      document.querySelectorAll<HTMLElement>("main [data-search-target]"),
    ).find((el) => el.dataset.searchTarget === hit.target);
    if (!row) return;
    stopFocus();
    if (row.tabIndex < 0) row.tabIndex = -1;
    row.focus({ preventScroll: true });
    row.scrollIntoView({ block: "center" });
  }
  observer.observe(document.body, {
    subtree: true,
    childList: true,
    attributes: true,
    attributeFilter: ["data-search-target"],
  });
  find();
}
let destination: Hit | undefined;
async function choose(hit?: Hit) {
  const signal = controller?.signal;
  if (!hit || !signal || checking.value) return;
  checking.value = true;
  try {
    if (!(await verify(signal))) return;
    destination = hit;
    open.value = false;
  } catch (e) {
    fail(signal, e);
  }
}
async function closed() {
  const hit = destination;
  destination = undefined;
  if (!hit) return;
  const signal = controller?.signal;
  await router.push({
    path: hit.path,
    query: hit.page ? { page: hit.page } : {},
  });
  if (!signal?.aborted) {
    reset();
    locate(hit);
  }
}
function enter(e: Event) {
  if (e instanceof KeyboardEvent && e.isComposing) return;
  e.preventDefault();
  void choose(results.value[selected.value]?.hit);
}
function keyboard(e: KeyboardEvent) {
  if (e.isComposing) return;
  if (e.ctrlKey && e.key.toLowerCase() === "k") {
    e.preventDefault();
    if (!open.value) void start();
    else input.value?.focus();
    return;
  }
  if (!open.value || !results.value.length || checking.value) return;
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    const n = results.value.length;
    selected.value =
      (selected.value + n + (e.key === "ArrowDown" ? 1 : -1)) % n;
    void nextTick(() =>
      document
        .getElementById("search-" + selected.value)
        ?.scrollIntoView?.({ block: "nearest" }),
    );
  }
}
window.addEventListener("keydown", keyboard);
onUnmounted(() => {
  window.removeEventListener("keydown", keyboard);
  reset();
  stopFocus();
});
</script>
<template>
  <ElButton
    text
    :icon="Search"
    aria-keyshortcuts="Control+k"
    :aria-label="t('globalSearch')"
    @click="start"
    >{{ t("globalSearch") }} <kbd>Ctrl+K</kbd></ElButton
  >
  <ElDialog
    v-model="open"
    :title="t('globalSearch')"
    width="580px"
    top="8vh"
    destroy-on-close
    @opened="input?.focus()"
    @close="!destination && reset()"
    @closed="closed"
  >
    <ElInput
      ref="input"
      v-model="query"
      :placeholder="t('searchHint')"
      :aria-label="t('globalSearch')"
      container-role="combobox"
      aria-controls="search-options"
      aria-expanded="true"
      :aria-activedescendant="results.length ? 'search-' + selected : undefined"
      @keydown.enter="enter"
    />
    <p v-if="loading || checking" role="status">{{ t("fetching") }}</p>
    <p v-if="error" role="alert">
      {{ t(error) }} <ElButton @click="start">{{ t("retry") }}</ElButton>
    </p>
    <p v-if="missing.length" role="status">
      {{ t("searchMissing", { sources: missing.map((k) => t(k)).join(", ") }) }}
    </p>
    <p v-if="!loading && !error && !results.length" role="status">
      {{ t("empty") }}
    </p>
    <div id="search-options" role="listbox" :aria-label="t('globalSearch')">
      <div
        v-for="({ hit }, index) in results"
        :id="'search-' + index"
        :key="index"
        role="option"
        :aria-selected="selected === index"
        @click="choose(hit)"
      >
        {{ hit.name ?? t(hit.key ?? hit.category) }}
        <small v-if="hit.name || hit.key">{{ t(hit.category) }}</small>
      </div>
    </div>
  </ElDialog>
</template>
<style scoped>
#search-options {
  max-height: 48vh;
  overflow: auto;
  margin-top: 10px;
}
[role="option"] {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding: 9px;
  cursor: pointer;
  overflow-wrap: anywhere;
}
small {
  flex-shrink: 0;
}
[role="option"]:hover {
  background: var(--el-fill-color);
}
[aria-selected="true"] {
  background: var(--el-color-primary-light-9);
  box-shadow: inset 3px 0 var(--el-color-primary);
}
</style>
