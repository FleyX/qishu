<script setup lang="ts">
import { useI18n } from "vue-i18n";
import { useNetwork, problem } from "./query";
const { t } = useI18n();
const { data, error, isPending } = useNetwork("/api/network/listeners");
</script>
<template>
  <h2>{{ t("netListen") }}</h2>
  <p v-if="isPending" role="status">{{ t("loading") }}</p>
  <p v-else-if="error" role="alert">
    {{ t(problem(error, "netListenFailure")) }}
  </p>
  <table v-else-if="data?.length">
    <thead>
      <tr>
        <th>{{ t("netListen") }}</th>
        <th>{{ t("netProcess") }}</th>
      </tr>
    </thead>
    <tbody>
      <tr v-for="(row, i) in data" :key="i">
        <td>{{ row.protocol }} {{ row.local }}</td>
        <td>{{ row.processes ?? t("scan_unavailable") }}</td>
      </tr>
    </tbody>
  </table>
  <p v-else>{{ t("empty") }}</p>
</template>
