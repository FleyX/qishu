<script setup lang="ts">
import { ref } from "vue";
import { ElInput, ElButton } from "element-plus";
import "element-plus/theme-chalk/el-input.css";
import { useI18n } from "vue-i18n";
const props = defineProps<{ change: boolean; busy: boolean }>();
const emit = defineEmits<{
  submit: [
    body:
      | { username: string; password: string }
      | { password: string; newPassword: string },
  ];
}>();
const { t } = useI18n();
const username = ref(""),
  password = ref(""),
  next = ref("");
function send() {
  emit(
    "submit",
    props.change
      ? { password: password.value, newPassword: next.value }
      : { username: username.value, password: password.value },
  );
}
</script>
<template>
  <form @submit.prevent="send">
    <h1>{{ t(change ? "change" : "login") }}</h1>
    <label v-if="!change"
      >{{ t("username")
      }}<ElInput
        v-model="username"
        required
        autocomplete="username"
        maxlength="64"
    /></label>
    <label
      >{{ t("password")
      }}<ElInput
        v-model="password"
        required
        type="password"
        autocomplete="current-password"
    /></label>
    <label v-if="change"
      >{{ t("next")
      }}<ElInput
        v-model="next"
        required
        type="password"
        autocomplete="new-password"
    /></label>
    <p v-if="change">{{ t("revoke") }}</p>
    <ElButton type="primary" native-type="submit" :loading="busy">{{
      t(change ? "change" : "login")
    }}</ElButton>
  </form>
</template>
<style scoped>
form {
  max-width: 360px;
  margin: 8vh auto;
  display: grid;
  gap: 18px;
}
h1 {
  font-size: 22px;
  margin: 0;
}
label {
  display: grid;
  gap: 6px;
}
p {
  margin: 0;
  color: var(--el-text-color-regular);
}
</style>
