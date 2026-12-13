<script setup lang="ts">
import Overview from "./features/monitor/Overview.vue";
import Navigation from "./features/navigation/Navigation.vue";
import Tasks from "./features/tasks/Tasks.vue";
</script>
<template>
  <Overview><Tasks recent /></Overview><Navigation favorites />
</template>
