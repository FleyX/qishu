<script setup lang="ts">
import DependencyNotice from "./features/environment/DependencyNotice.vue";
import { pageFeatures } from "./features/environment/impact";
import { defineAsyncComponent } from "vue";
import { trackingInstallation } from "./features/packages/installation";
import InstallProgress from "./features/packages/InstallProgress.vue";
import GlobalSearch from "./features/search/GlobalSearch.vue";
import { useEvents } from "./features/environment/events";
import AuthForm from "./features/auth/AuthForm.vue";
import { useSession } from "./features/auth/session";
import { useRoute } from "vue-router";
import { watch, provide, computed, ref, watchEffect, onUnmounted } from "vue";
import { useI18n } from "vue-i18n";
import { ElButton, ElIcon, ElConfigProvider } from "element-plus";
import zh from "element-plus/es/locale/lang/zh-cn";
import en from "element-plus/es/locale/lang/en";
import {
  ArrowDown,
  ArrowRight,
  Bell,
  DataLine,
  Fold,
  Expand,
  Monitor,
  Moon,
  Sunny,
} from "@element-plus/icons-vue";
import { navigation, visiblePages } from "./navigation";
const { t, locale } = useI18n();
const { user, failure, isPending, refetch, busy, notice, submit } =
  useSession();
const route = useRoute();
const searchService = ref("");
const searchTarget = ref("");
provide("searchTarget", () => searchTarget.value);
provide("searchService", () => searchService.value);
const disconnected = useEvents(user);
const tracking = ref(false);
provide(trackingInstallation, tracking);
watch(
  [
    () => user.value?.username,
    () => user.value?.role,
    () => user.value?.observation,
  ],
  () => {
    tracking.value = false;
  },
);
const path = computed(() => route.matched[0]?.path);
const dependencyPath = computed(() =>
  path.value === "/zfs/snapshots" && route.query.view === "schedules"
    ? "/zfs/schedules"
    : (path.value ?? ""),
);
const page = computed(() =>
  navigation.find((item) => item.path === path.value),
);
const admin = computed(() => user.value?.role === "admin");
const observation = computed(() => user.value?.observation === true);
const Overview = defineAsyncComponent(
  () => import("./features/monitor/Overview.vue"),
);
const observationPages = new Set([
  "/diagnostics",
  "/",
  "/disks",
  "/zfs/pools",
  "/zfs/datasets",
  "/zfs/snapshots",
  "/tasks",
  "/linux/users",
  "/linux/groups",
  "/services",
  "/processes",
  "/network",
  "/shares",
  "/journal",
]);
const denied = computed(
  () =>
    ((page.value?.admin || dependencyPath.value === "/zfs/schedules") &&
      !admin.value) ||
    (observation.value && !observationPages.has(dependencyPath.value)),
);
const title = computed(() => {
  if (isPending.value) return "loading";
  if (failure.value) return "brand";
  if (!user.value) return "login";
  return page.value?.category ?? "home";
});
const groups = computed(() => {
  const result = new Map<string, typeof navigation>();
  for (const item of visiblePages(admin.value)) {
    if (observation.value && !observationPages.has(item.path)) continue;
    if (item.group === "account") continue;
    const items = result.get(item.group) ?? [];
    items.push(item);
    result.set(item.group, items);
  }
  const dock = result.get("dock") ?? [];
  result.delete("dock");
  return [Array.from(result), [["dock", dock] as const]];
});
const closed = ref(
  new Set(localStorage.getItem("closedGroups")?.split(",").filter(Boolean)),
);
function toggle(group: string) {
  if (closed.value.has(group)) closed.value.delete(group);
  else closed.value.add(group);
  localStorage.setItem("closedGroups", [...closed.value].join(","));
}
const accountOpen = ref(false);
const accountButton = ref<HTMLButtonElement>();
function closeAccount() {
  accountOpen.value = false;
  accountButton.value?.focus();
}
function leaveAccount(event: FocusEvent) {
  if (
    !(event.currentTarget as HTMLElement).contains(
      event.relatedTarget as Node | null,
    )
  )
    accountOpen.value = false;
}
watch(
  [() => user.value?.username, () => user.value?.role, disconnected, path],
  () => {
    accountOpen.value = false;
    searchService.value = "";
    searchTarget.value = "";
  },
);
watch(
  () => route.path,
  () => {
    accountOpen.value = false;
    if (user.value) notice.value = "";
  },
);
const collapsed = ref(localStorage.getItem("collapsed") === "true");
const sidebar = ref<HTMLElement>();
watch(
  [sidebar, path, admin, collapsed, locale],
  () => {
    // 直接访问或切换语言时，当前入口可能在固定底栏下方。
    (
      sidebar.value?.querySelector<HTMLElement>(
        '.links [aria-current="page"]',
      ) ?? sidebar.value?.querySelector<HTMLElement>(".links .current")
    )?.scrollIntoView?.({ block: "nearest" });
  },
  { flush: "post" },
);
const themes = ["system", "light", "dark"] as const;
const theme = ref(
  themes.find((v) => v === localStorage.getItem("theme")) ?? "system",
);
const scheme = window.matchMedia("(prefers-color-scheme: dark)");
const prefersDark = ref(scheme.matches);
function syncScheme() {
  prefersDark.value = scheme.matches;
}
scheme.addEventListener("change", syncScheme);
onUnmounted(() => scheme.removeEventListener("change", syncScheme));
function cycleTheme() {
  theme.value = themes[(themes.indexOf(theme.value) + 1) % themes.length];
}
watchEffect(() => {
  document.documentElement.lang = locale.value;
  document.title = t(title.value) + " · " + t("brand");
  document.documentElement.classList.toggle(
    "dark",
    theme.value === "dark" || (theme.value === "system" && prefersDark.value),
  );
  localStorage.setItem("theme", theme.value);
  localStorage.setItem("locale", locale.value);
  localStorage.setItem("collapsed", String(collapsed.value));
});
</script>
<template>
  <ElConfigProvider :locale="locale === 'en' ? en : zh">
    <div class="shell" :class="{ collapsed: user && collapsed, guest: !user }">
      <aside v-if="user">
        <div class="brand">
          <img src="/logo.svg" :alt="t('brand')" /><strong v-if="!collapsed">{{
            t("brandFull")
          }}</strong>
        </div>
        <nav ref="sidebar">
          <div
            v-for="(section, index) in groups"
            :key="index"
            :class="index ? 'dock' : 'links'"
          >
            <div v-for="[group, items] in section" :key="group">
              <button
                v-if="!collapsed && group && group !== 'dock'"
                class="group"
                :class="{ current: page?.group === group }"
                :aria-expanded="!closed.has(group)"
                @click="toggle(group)"
              >
                {{ t(group) }}
                <ElIcon
                  ><ArrowRight v-if="closed.has(group)" /><ArrowDown v-else
                /></ElIcon>
              </button>
              <template v-if="collapsed || !closed.has(group)">
                <RouterLink
                  v-for="item in items"
                  :key="item.path"
                  :to="item.path"
                  :title="t(item.category)"
                  :aria-label="t(item.category)"
                >
                  <ElIcon :size="18"><component :is="item.icon" /></ElIcon
                  ><span v-if="!collapsed">{{ t(item.category) }}</span>
                </RouterLink>
              </template>
            </div>
          </div>
        </nav>
      </aside>
      <header>
        <template v-if="user">
          <ElButton
            text
            :icon="collapsed ? Expand : Fold"
            :title="t(collapsed ? 'expand' : 'fold')"
            :aria-label="t(collapsed ? 'expand' : 'fold')"
            :aria-expanded="!collapsed"
            @click="collapsed = !collapsed"
          />
          <RouterLink class="root-link" to="/">{{ t("brand") }}</RouterLink>
          <ElIcon><ArrowRight /></ElIcon
          ><strong aria-current="page">{{ denied ? "403" : t(title) }}</strong>
        </template>
        <div class="tools">
          <GlobalSearch
            v-if="user && !disconnected && !observation"
            :key="user.username + '/' + user.role"
            :user="user"
            @service="searchService = $event"
            @target="searchTarget = $event"
          />
          <template v-if="user && !observation">
            <InstallProgress
              v-if="tracking && admin && !disconnected"
              :on-page="path === '/packages'"
            />
            <RouterLink
              v-if="admin"
              to="/operations"
              :aria-label="t('operations')"
              :title="t('operations')"
              ><ElIcon><DataLine /></ElIcon
            ></RouterLink>
            <RouterLink
              to="/notifications"
              :aria-label="t('notifications')"
              :title="t('notifications')"
              ><ElIcon><Bell /></ElIcon
            ></RouterLink>
          </template>
          <div
            class="account"
            @focusout="leaveAccount"
            @keydown.esc="closeAccount"
          >
            <button
              v-if="user"
              ref="accountButton"
              :aria-expanded="accountOpen"
              @click="accountOpen = !accountOpen"
            >
              <span class="avatar">{{
                user.username.slice(0, 1).toUpperCase()
              }}</span>{{ t(user.role) }}<ElIcon><ArrowDown /></ElIcon>
            </button>
            <div v-show="!user || accountOpen" :class="{ menu: user }">
              <strong v-if="user">{{ user.username }}</strong>
              <ElButton
                text
                @click="locale = locale === 'en' ? 'zh-CN' : 'en'"
                >{{ t("language") }}</ElButton
              >
              <ElButton
                text
                :icon="{ system: Monitor, dark: Moon, light: Sunny }[theme]"
                :title="t('theme')"
                @click="cycleTheme"
                >{{ t(theme) }}</ElButton
              >
              <template v-if="user">
                <ElButton
                  v-if="!observation"
                  text
                  @click="
                    closeAccount();
                    notice = '';
                    $router.push('/password');
                  "
                  >{{ t("change") }}</ElButton
                >
                <ElButton
                  text
                  :disabled="busy"
                  @click="
                    closeAccount();
                    submit();
                  "
                  >{{ t("logout") }}</ElButton
                >
              </template>
            </div>
          </div>
        </div>
      </header>
      <main
        :key="user ? user.username + '/' + user.role + '/' + observation : ''"
      >
        <p v-if="observation" role="status">{{ t("observation") }}</p>
        <p v-if="isPending" role="status">{{ t("loading") }}</p>
        <div v-else-if="failure" role="alert">
          {{ t(failure) }}
          <ElButton @click="refetch()">{{ t("retry") }}</ElButton>
        </div>
        <template v-else>
          <p v-if="user && disconnected" role="alert">{{ t("streamLost") }}</p>
          <p v-if="notice && user && path !== '/password'" role="alert">
            {{ t(notice) }}
          </p>
          <DependencyNotice
            v-if="user && !denied && path && pageFeatures[path]"
            :key="JSON.stringify([user.username, user.role, observation, path])"
            :path="dependencyPath"
            :disconnected="disconnected"
          />
          <AuthForm
            v-if="!user"
            key="login"
            :notice="notice"
            :change="false"
            :busy="busy"
            @submit="submit"
          />
          <p v-else-if="observation && denied" role="alert">
            {{ t("observationDenied") }}
          </p>
          <Overview v-else-if="observation && path === '/'" />
          <RouterView v-else-if="path === '/password'" v-slot="{ Component }"
            ><component
              :is="Component"
              :notice="notice"
              :account="user.username"
              :change="true"
              :busy="busy"
              @submit="submit"
          /></RouterView>
          <p v-else-if="denied" role="alert">
            {{ t("adminOnly") }}
          </p>
          <RouterView v-else-if="path === '/navigation'" v-slot="{ Component }"
            ><component :is="Component" :admin="user.role === 'admin'"
          /></RouterView>
          <RouterView
            v-else-if="
              [
                '/notifications',
                '/network',
                '/protection',
                '/journal',
                '/power',
                '/shares',
                '/files',
                '/cloud',
                '/replication',
                '/linux/users',
                '/linux/groups',
                '/processes',
                '/services',
                '/disks',
                '/zfs/datasets',
                '/zfs/snapshots',
                '/zfs/pools',
              ].includes(path ?? '')
            "
            v-slot="{ Component }"
          >
            <component
              :is="Component"
              :key="user.username + user.role"
              :admin="
                user.role === 'admin' &&
                !disconnected &&
                (!observation || path === '/shares' || path === '/journal')
              "
              v-bind="path === '/shares' ? { observation } : {}"
            />
          </RouterView>
          <p v-else-if="route.name === 'packages' && disconnected" role="alert">
            {{ t("unavailable") }}
          </p>
          <RouterView
            v-else-if="path === '/' || path === '/diagnostics'"
            v-slot="{ Component }"
          >
            <component :is="Component" :disconnected="disconnected" />
          </RouterView>
          <RouterView v-else />
        </template>
      </main>
    </div>
  </ElConfigProvider>
</template>
