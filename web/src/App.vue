<script setup lang="ts">
import { ref, watchEffect, onUnmounted } from "vue";
import { useI18n } from "vue-i18n";
import { ElButton, ElIcon, ElConfigProvider } from "element-plus";
import zh from "element-plus/es/locale/lang/zh-cn";
import en from "element-plus/es/locale/lang/en";
import {
  Fold,
  Expand,
  House,
  Monitor,
  Moon,
  Sunny,
} from "@element-plus/icons-vue";
const { t, locale } = useI18n();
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
  document.title = t("home") + " · " + t("brand");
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
        <nav>
          <RouterLink to="/" :title="t('home')" :aria-label="t('home')"
            ><ElIcon :size="18"><House /></ElIcon
            ><span v-if="!collapsed">{{ t("home") }}</span></RouterLink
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
        <span>{{ t("home") }}</span>
        <div class="tools">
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
        </div>
      </header>
      <main><RouterView /></main>
    </div>
  </ElConfigProvider>
</template>
