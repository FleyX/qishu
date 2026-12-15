<script setup lang="ts">
import GlobalSearch from "./features/search/GlobalSearch.vue";
import { useEvents } from "./features/environment/events";
import AuthForm from "./features/auth/AuthForm.vue";
import { useSession } from "./features/auth/session";
import { useRoute } from "vue-router";
import { provide, computed, ref, watchEffect, onUnmounted } from "vue";
import { useI18n } from "vue-i18n";
import { ElButton, ElIcon, ElConfigProvider } from "element-plus";
import zh from "element-plus/es/locale/lang/zh-cn";
import en from "element-plus/es/locale/lang/en";
import {
  Tools,
  Bell,
  SwitchButton,
  Lock,
  Upload,
  Fold,
  Expand,
  House,
  Timer,
  Coin,
  Connection,
  FolderOpened,
  Camera,
  Grid,
  User,
  Document,
  Setting,
  Monitor,
  List,
  Moon,
  Sunny,
} from "@element-plus/icons-vue";
const { t, locale } = useI18n();
const { user, failure, isPending, refetch, busy, notice, submit } =
  useSession();
const route = useRoute();
const searchService = ref("");
provide("searchService", () => searchService.value);
const disconnected = useEvents(user);
const adminPages = [
  { name: "replication", icon: List },
  { name: "cloud", icon: Upload },
  { name: "diagnostics", icon: Monitor },
  { name: "packages", icon: List },
  { name: "operations", icon: List },
  { name: "accounts", icon: User },
  { name: "journal", icon: Document },
  { name: "audit", icon: Document },
  { name: "power", icon: SwitchButton },
  { name: "settings", icon: Setting },
];
const page = computed(() =>
  route.name === "shares" || route.name === "fileManager"
    ? { name: route.name }
    : adminPages.find((p) => p.name === route.name),
);
const title = computed(() =>
  isPending.value
    ? "loading"
    : failure.value
      ? "brand"
      : !user.value
        ? "login"
        : route.path === "/password"
          ? "change"
          : route.path === "/network"
            ? "networkStatus"
            : route.path === "/navigation"
              ? "navigation"
              : route.path === "/notifications"
                ? "notifications"
                : route.path === "/zfs/pools"
                  ? "pools"
                  : route.path === "/zfs/schedules"
                    ? "schedules"
                    : route.path === "/zfs/snapshots"
                      ? "snapshots"
                      : route.path === "/zfs/datasets"
                        ? "datasets"
                        : route.path === "/linux/users"
                          ? "linuxUsers"
                          : route.path === "/linux/groups"
                            ? "linuxGroups"
                            : route.path === "/processes"
                              ? "processes"
                              : route.path === "/services"
                                ? "services"
                                : route.path === "/disks"
                                  ? "disks"
                                  : route.path === "/tasks"
                                    ? "tasks"
                                    : route.path === "/protection"
                                      ? "protection"
                                      : (page.value?.name ?? "home"),
);
const collapsed = ref(localStorage.getItem("collapsed") === "true");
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
    <div class="shell" :class="{ collapsed }">
      <aside>
        <div class="brand">
          <img src="/logo.svg" :alt="t('brand')" /><strong v-if="!collapsed">{{
            t("brand")
          }}</strong>
        </div>
        <nav v-if="user">
          <RouterLink to="/" :title="t('home')" :aria-label="t('home')"
            ><ElIcon :size="18"><House /></ElIcon
            ><span v-if="!collapsed">{{ t("home") }}</span></RouterLink
          >
          <RouterLink
            to="/navigation"
            :title="t('navigation')"
            :aria-label="t('navigation')"
            ><ElIcon :size="18"><Grid /></ElIcon
            ><span v-if="!collapsed">{{ t("navigation") }}</span></RouterLink
          >
          <RouterLink
            to="/services"
            :title="t('services')"
            :aria-label="t('services')"
            ><ElIcon :size="18"><Tools /></ElIcon
            ><span v-if="!collapsed">{{ t("services") }}</span></RouterLink
          >
          <RouterLink
            to="/processes"
            :title="t('processes')"
            :aria-label="t('processes')"
            ><ElIcon :size="18"><Monitor /></ElIcon
            ><span v-if="!collapsed">{{ t("processes") }}</span></RouterLink
          >
          <RouterLink to="/disks" :title="t('disks')" :aria-label="t('disks')"
            ><ElIcon :size="18"><Coin /></ElIcon
            ><span v-if="!collapsed">{{ t("disks") }}</span></RouterLink
          >
          <RouterLink
            to="/zfs/pools"
            :title="t('pools')"
            :aria-label="t('pools')"
            ><ElIcon :size="18"><Connection /></ElIcon
            ><span v-if="!collapsed">{{ t("pools") }}</span></RouterLink
          >
          <RouterLink
            to="/zfs/datasets"
            :title="t('datasets')"
            :aria-label="t('datasets')"
            ><ElIcon :size="18"><FolderOpened /></ElIcon
            ><span v-if="!collapsed">{{ t("datasets") }}</span></RouterLink
          >
          <RouterLink
            to="/protection"
            :title="t('protection')"
            :aria-label="t('protection')"
            ><ElIcon :size="18"><Lock /></ElIcon
            ><span v-if="!collapsed">{{ t("protection") }}</span></RouterLink
          >
          <RouterLink
            to="/zfs/snapshots"
            :title="t('snapshots')"
            :aria-label="t('snapshots')"
            ><ElIcon :size="18"><Camera /></ElIcon
            ><span v-if="!collapsed">{{ t("snapshots") }}</span></RouterLink
          >
          <RouterLink
            to="/zfs/schedules"
            :title="t('schedules')"
            :aria-label="t('schedules')"
            ><ElIcon :size="18"><Timer /></ElIcon
            ><span v-if="!collapsed">{{ t("schedules") }}</span></RouterLink
          >
          <div v-if="!collapsed" class="identity-label">
            {{ t("linuxSection") }}
          </div>
          <RouterLink
            to="/linux/users"
            :title="t('linuxUsers')"
            :aria-label="t('linuxUsers')"
            ><ElIcon :size="18"><User /></ElIcon
            ><span v-if="!collapsed">{{ t("linuxUsers") }}</span></RouterLink
          >
          <RouterLink
            to="/linux/groups"
            :title="t('linuxGroups')"
            :aria-label="t('linuxGroups')"
            ><ElIcon :size="18"><List /></ElIcon
            ><span v-if="!collapsed">{{ t("linuxGroups") }}</span></RouterLink
          >
          <RouterLink
            v-if="user.role === 'admin'"
            to="/shares"
            :title="t('shares')"
            :aria-label="t('shares')"
            ><ElIcon :size="18"><FolderOpened /></ElIcon
            ><span v-if="!collapsed">{{ t("shares") }}</span></RouterLink
          >
          <RouterLink
            v-if="user.role === 'admin'"
            to="/files"
            :title="t('fileManager')"
            :aria-label="t('fileManager')"
            ><ElIcon :size="18"><Document /></ElIcon
            ><span v-if="!collapsed">{{ t("fileManager") }}</span></RouterLink
          >
          <RouterLink to="/tasks" :title="t('tasks')" :aria-label="t('tasks')"
            ><ElIcon :size="18"><Timer /></ElIcon
            ><span v-if="!collapsed">{{ t("tasks") }}</span></RouterLink
          >
          <RouterLink
            to="/network"
            :title="t('networkStatus')"
            :aria-label="t('networkStatus')"
            ><ElIcon :size="18"><Connection /></ElIcon
            ><span v-if="!collapsed">{{ t("networkStatus") }}</span></RouterLink
          >
          <template v-if="user.role === 'admin'">
            <RouterLink
              v-for="item in adminPages"
              :key="item.name"
              :to="{ name: item.name }"
              :title="t(item.name)"
              :aria-label="t(item.name)"
              ><ElIcon :size="18"><component :is="item.icon" /></ElIcon
              ><span v-if="!collapsed">{{ t(item.name) }}</span></RouterLink
            >
          </template>
          <RouterLink
            to="/notifications"
            :title="t('notifications')"
            :aria-label="t('notifications')"
            ><ElIcon :size="18"><Bell /></ElIcon
            ><span v-if="!collapsed">{{ t("notifications") }}</span></RouterLink
          >
        </nav>
      </aside>
      <header>
        <ElButton
          text
          :icon="collapsed ? Expand : Fold"
          :aria-label="t(collapsed ? 'expand' : 'fold')"
          :aria-expanded="!collapsed"
          @click="collapsed = !collapsed"
        />
        <span>{{ t(title) }}</span>
        <div class="tools">
          <GlobalSearch
            v-if="user && !disconnected"
            :key="user.username + '/' + user.role"
            :user="user"
            @service="searchService = $event"
            :admin-pages="adminPages.map((p) => p.name)"
          />
          <ElButton text @click="locale = locale === 'en' ? 'zh-CN' : 'en'">{{
            t("language")
          }}</ElButton>
          <ElButton
            text
            :icon="{ system: Monitor, dark: Moon, light: Sunny }[theme]"
            :title="t('theme')"
            @click="cycleTheme"
            >{{ t(theme) }}</ElButton
          >
          <template v-if="user">
            <ElButton
              text
              @click="
                notice = '';
                $router.push('/password');
              "
              >{{ t("change") }}</ElButton
            >
            <ElButton text :disabled="busy" @click="submit()"
              >{{ t("logout") }} · {{ user.username }}</ElButton
            >
          </template>
        </div>
      </header>
      <main :key="user ? user.username + '/' + user.role : ''">
        <p v-if="isPending" role="status">{{ t("loading") }}</p>
        <div v-else-if="failure" role="alert">
          {{ t(failure) }}
          <ElButton @click="refetch()">{{ t("retry") }}</ElButton>
        </div>
        <template v-else>
          <p v-if="user && disconnected" role="alert">{{ t("streamLost") }}</p>
          <p v-if="notice" role="alert">{{ t(notice) }}</p>
          <AuthForm
            v-if="!user"
            key="login"
            :change="false"
            :busy="busy"
            @submit="submit"
          />
          <RouterView
            v-else-if="route.path === '/password'"
            v-slot="{ Component }"
            ><component
              :is="Component"
              :change="true"
              :busy="busy"
              @submit="submit"
          /></RouterView>
          <p v-else-if="page && user.role !== 'admin'" role="alert">
            {{ t("adminOnly") }}
          </p>
          <RouterView
            v-else-if="route.path === '/navigation'"
            v-slot="{ Component }"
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
                '/zfs/schedules',
                '/zfs/pools',
              ].includes(route.path)
            "
            v-slot="{ Component }"
          >
            <component
              :is="Component"
              :key="user.username + user.role"
              :admin="user.role === 'admin' && !disconnected"
            />
          </RouterView>
          <p v-else-if="route.name === 'packages' && disconnected" role="alert">
            {{ t("unavailable") }}
          </p>
          <RouterView v-else-if="route.path === '/'" v-slot="{ Component }">
            <component :is="Component" :disconnected="disconnected" />
          </RouterView>
          <RouterView v-else />
        </template>
      </main>
    </div>
  </ElConfigProvider>
</template>

<style scoped>
.identity-label {
  font-size: 12px;
  padding: 8px 18px;
  opacity: 0.8;
}
</style>
