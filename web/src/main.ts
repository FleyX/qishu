import { createApp } from "vue";
import { createPinia } from "pinia";
import { VueQueryPlugin } from "@tanstack/vue-query";
import { createRouter, createWebHistory } from "vue-router";
import "element-plus/theme-chalk/el-button.css";
import "element-plus/theme-chalk/el-icon.css";
import "element-plus/theme-chalk/base.css";
import "element-plus/theme-chalk/dark/css-vars.css";
import "./style.scss";
import App from "./App.vue";
import AuthForm from "./features/auth/AuthForm.vue";
import { i18n } from "./i18n";

const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: "/power",
      name: "power",
      component: () => import("./features/power/Power.vue"),
    },
    {
      path: "/files",
      name: "fileManager",
      component: () => import("./features/files/Files.vue"),
    },
    {
      path: "/shares",
      name: "shares",
      component: () => import("./features/shares/Shares.vue"),
    },
    {
      path: "/protection",
      component: () => import("./features/zfs/Protection.vue"),
    },
    {
      path: "/zfs/schedules",
      redirect: (to) => ({
        path: "/zfs/snapshots",
        query: { ...to.query, view: "schedules" },
      }),
    },
    {
      path: "/replication",
      name: "replication",
      component: () => import("./features/zfs/Replication.vue"),
    },
    {
      path: "/zfs/snapshots",
      component: () => import("./features/zfs/SnapshotPage.vue"),
    },
    {
      path: "/cloud",
      name: "cloud",
      component: () => import("./features/remotes/Remotes.vue"),
    },
    {
      path: "/zfs/datasets",
      component: () => import("./features/zfs/Datasets.vue"),
    },
    { path: "/zfs/pools", component: () => import("./features/zfs/Pools.vue") },
    ...["users", "groups"].map((kind) => ({
      path: "/linux/" + kind,
      props: { groups: kind === "groups" },
      component: () => import("./features/identities/Identities.vue"),
    })),
    {
      path: "/processes",
      component: () => import("./features/processes/Processes.vue"),
    },
    {
      path: "/services",
      component: () => import("./features/services/Services.vue"),
    },
    { path: "/disks", component: () => import("./features/disks/Disks.vue") },
    { path: "/tasks", component: () => import("./features/tasks/Tasks.vue") },
    {
      path: "/notifications",
      component: () => import("./features/auth/Notifications.vue"),
    },
    {
      path: "/network",
      component: () => import("./features/network/Network.vue"),
    },
    {
      path: "/packages",
      name: "packages",
      component: () => import("./features/packages/Packages.vue"),
    },
    {
      path: "/diagnostics",
      name: "diagnostics",
      component: () => import("./features/environment/Environment.vue"),
      props: { diagnostics: true },
    },
    {
      path: "/operations",
      name: "operations",
      component: () => import("./features/environment/Operations.vue"),
    },
    {
      path: "/accounts",
      name: "accounts",
      component: () => import("./features/auth/Accounts.vue"),
    },
    {
      path: "/journal",
      name: "journal",
      component: () => import("./features/journal/Journal.vue"),
    },
    {
      path: "/audit",
      name: "audit",
      component: () => import("./features/auth/Audit.vue"),
    },
    {
      path: "/password",
      component: AuthForm,
    },
    {
      path: "/",
      component: () => import("./Home.vue"),
    },
    {
      path: "/navigation",
      component: () => import("./features/navigation/Navigation.vue"),
    },
    {
      path: "/settings",
      name: "settings",
      component: () => import("./features/settings/Settings.vue"),
    },
    { path: "/:pathMatch(.*)*", redirect: "/" },
  ],
});
createApp(App)
  .use(createPinia())
  .use(VueQueryPlugin)
  .use(i18n)
  .use(router)
  .mount("#app");
