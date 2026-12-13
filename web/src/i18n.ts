import { createI18n } from "vue-i18n";
export const i18n = createI18n({
  legacy: false,
  locale: localStorage.getItem("locale") === "en" ? "en" : "zh-CN",
  fallbackLocale: "zh-CN",
  messages: {
    "zh-CN": {
      brand: "栖枢",
      home: "概览",
      fold: "收起导航",
      expand: "展开导航",
      language: "English",
      system: "跟随系统",
      light: "浅色",
      dark: "深色",
      theme: "切换主题",
    },
    en: {
      brand: "Qishu",
      home: "Overview",
      fold: "Collapse navigation",
      expand: "Expand navigation",
      language: "简体中文",
      system: "System",
      light: "Light",
      dark: "Dark",
      theme: "Switch theme",
    },
  },
});
