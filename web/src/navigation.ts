import {
  Tools,
  Bell,
  SwitchButton,
  Lock,
  Upload,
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
  DataLine,
  Share,
  Files,
  Cpu,
  AlarmClock,
  Download,
  Tickets,
  UserFilled,
} from "@element-plus/icons-vue";
import type { Component } from "vue";

function entry(
  group: string,
  category: string,
  path: string,
  icon: Component,
  admin = false,
) {
  return { group, category, path, icon, admin };
}

export const navigation = [
  entry("", "home", "/", House),
  entry("", "navigation", "/navigation", Grid),
  entry("storageGroup", "disks", "/disks", Coin),
  entry("storageGroup", "pools", "/zfs/pools", Connection),
  entry("storageGroup", "datasets", "/zfs/datasets", FolderOpened),
  entry("protectionGroup", "protection", "/protection", Lock),
  entry("protectionGroup", "snapshots", "/zfs/snapshots", Camera),
  entry("protectionGroup", "schedules", "/zfs/schedules", AlarmClock, true),
  entry("protectionGroup", "replication", "/replication", Share, true),
  entry("protectionGroup", "cloud", "/cloud", Upload, true),
  entry("filesGroup", "fileManager", "/files", Files, true),
  entry("filesGroup", "shares", "/shares", Share, true),
  entry("filesGroup", "linuxUsers", "/linux/users", User),
  entry("filesGroup", "linuxGroups", "/linux/groups", List),
  entry("automationGroup", "tasks", "/tasks", Timer),
  entry("automationGroup", "operations", "/operations", DataLine, true),
  entry("systemGroup", "services", "/services", Tools),
  entry("systemGroup", "processes", "/processes", Cpu),
  entry("systemGroup", "networkStatus", "/network", Connection),
  entry("systemGroup", "journal", "/journal", Document, true),
  entry("systemGroup", "power", "/power", SwitchButton, true),
  entry("systemGroup", "packages", "/packages", Download, true),
  entry("systemGroup", "diagnostics", "/diagnostics", Monitor, true),
  entry("panelGroup", "accounts", "/accounts", UserFilled, true),
  entry("panelGroup", "audit", "/audit", Tickets, true),
  entry("dock", "notifications", "/notifications", Bell),
  entry("dock", "settings", "/settings", Setting, true),
  entry("account", "change", "/password", Lock),
];

export function visiblePages(admin: boolean) {
  return navigation.filter((item) => admin || !item.admin);
}
