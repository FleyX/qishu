<script setup lang="ts">
import { ref } from "vue";
import { ElInput, ElButton } from "element-plus";
import "element-plus/theme-chalk/el-input.css";
import { useI18n } from "vue-i18n";
const props = defineProps<{
  change: boolean;
  busy: boolean;
  notice?: string;
  account?: string;
}>();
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
const repeated = ref("");
const mismatch = ref(false);
function send() {
  if (props.change && next.value !== repeated.value) {
    mismatch.value = true;
    return;
  }

  emit(
    "submit",
    props.change
      ? { password: password.value, newPassword: next.value }
      : { username: username.value, password: password.value },
  );
}
</script>
<template>
  <form @submit.prevent="send" @input="mismatch = false">
    <div class="brand">
      <img src="/logo.svg" alt="" /><strong>{{ t("brandFull") }}</strong>
    </div>
    <h1>{{ t(change ? "change" : "login") }}</h1>
    <p v-if="account">{{ t("username") }} · {{ account }}</p>
    <label v-else
      >{{ t("username")
      }}<ElInput
        v-model="username"
        required
        autocomplete="username"
        maxlength="64"
    /></label>
    <label
      >{{ t(change ? "password" : "loginPassword")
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
    <label v-if="change"
      >{{ t("repeatPassword")
      }}<ElInput
        v-model="repeated"
        type="password"
        autocomplete="new-password"
        required
    /></label>
    <p v-if="mismatch || notice" role="alert">
      {{ t(mismatch ? "passwordMismatch" : notice!) }}
    </p>
    <p v-if="change">{{ t("revoke") }}</p>
    <ElButton type="primary" native-type="submit" :loading="busy">{{
      t(change ? "change" : "login")
    }}</ElButton>
  </form>
</template>
<style scoped>
form {
  max-width: 430px;
  padding: 32px;
  margin: 0 auto;
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color);
  border-radius: var(--el-border-radius-base);
  overflow-wrap: anywhere;
  display: grid;
  gap: 14px;
}
.brand {
  color: inherit;
  padding: 0;
  height: auto;
}
.brand img {
  background: #132338;
}
[role="alert"] {
  color: var(--el-color-warning);
}
@media (min-height: 850px) {
  form {
    margin: 6vh auto;
  }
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
