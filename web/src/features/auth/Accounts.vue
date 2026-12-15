<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { ElButton, ElInput, ElDialog } from "element-plus";
import "element-plus/theme-chalk/el-dialog.css";
import "element-plus/theme-chalk/el-overlay.css";
import "element-plus/theme-chalk/el-input.css";
import { useI18n } from "vue-i18n";
import { request } from "../../api";
import type { paths } from "../../openapi";
import { write, message } from "./session";
import AdminList from "../../components/ResultList.vue";
type API = paths["/api/accounts"];
type Accounts =
  API["get"]["responses"][200]["content"]["application/json"]["data"];
type Mutation = API["post"]["requestBody"]["content"]["application/json"];
type Status =
  API["post"]["responses"][200]["content"]["application/json"]["data"];
const { t } = useI18n();
const client = useQueryClient();
const { data, error, isPending, refetch } = useQuery({
  queryKey: ["accounts"],
  retry: false,
  gcTime: 0,
  refetchOnReconnect: false,
  queryFn: async ({ signal }) => {
    const rows = await request<Accounts>("accounts", { signal });
    if (
      !Array.isArray(rows) ||
      rows.some(
        (r) =>
          !Number.isSafeInteger(r.id) ||
          typeof r.username !== "string" ||
          typeof r.disabled !== "boolean" ||
          !["admin", "reader"].includes(r.role),
      )
    )
      throw new Error();
    return rows;
  },
});
const draft = ref<Mutation>(),
  busy = ref(false),
  failure = ref(""),
  saved = ref(false);
watch(error, (value) => {
  if (value) draft.value = undefined;
});
const operation = computed(() => draft.value?.action + "_" + draft.value?.role);
const strong = computed(() =>
  ["create_admin", "switch_reader", "enable_admin", "delete_admin"].includes(
    operation.value,
  ),
);
function open(
  action: Mutation["action"],
  role: Mutation["role"],
  account?: Accounts[number],
) {
  draft.value = {
    action,
    role,
    id: account?.id,
    username: account?.username ?? "",
  };
  failure.value = "";
  saved.value = false;
}
async function save() {
  const m = draft.value;
  if (!m || busy.value) return;
  failure.value = "";
  busy.value = true;
  try {
    const result = await request<Status>("accounts", await write({ ...m }));
    if (result?.status !== "ok") throw new Error();
    draft.value = undefined;
    saved.value = true;
    await client.invalidateQueries({ queryKey: ["session"] });
    await client.invalidateQueries({ queryKey: ["accounts"] });
  } catch (e) {
    m.password = "";
    m.confirmed = false;
    failure.value = message(e);
    if (failure.value === "invalid_credentials")
      failure.value = "wrong_current_password";
    if (failure.value === "forbidden") await refetch();
    if (failure.value === "unauthorized" || failure.value === "forbidden")
      await client.invalidateQueries({ queryKey: ["session"] });
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <p v-if="saved" role="status">{{ t("saved") }}</p>
  <AdminList
    :pending="isPending"
    :error="error"
    :empty="!data?.length"
    @refresh="refetch()"
  >
    <template #actions>
      <template v-if="!error && !isPending">
        <ElButton type="primary" @click="open('create', 'reader')">{{
          t("create_reader")
        }}</ElButton>
        <ElButton @click="open('create', 'admin')">{{
          t("create_admin")
        }}</ElButton>
      </template>
    </template>
    <thead>
      <tr>
        <th
          v-for="col in ['username', 'role', 'state', 'operation']"
          :key="col"
        >
          {{ t(col) }}
        </th>
      </tr>
    </thead>
    <tbody>
      <tr v-for="row in data" :data-search-target="row.username" :key="row.id">
        <td>{{ row.username }}</td>
        <td>{{ t(row.role) }}</td>
        <td>{{ t(row.disabled ? "disabled" : "enabled") }}</td>
        <td>
          <ElButton @click="open('switch', row.role, row)">{{
            t("switch_" + row.role)
          }}</ElButton>
          <ElButton
            @click="open(row.disabled ? 'enable' : 'disable', row.role, row)"
            >{{ t(row.disabled ? "enable" : "disable") }}</ElButton
          >
          <ElButton
            type="danger"
            plain
            @click="open('delete', row.role, row)"
            >{{ t("remove") }}</ElButton
          >
        </td>
      </tr>
    </tbody>
  </AdminList>
  <ElDialog
    :model-value="!!draft"
    :title="draft ? t(operation) : ''"
    width="460px"
    :close-on-click-modal="false"
    :show-close="!busy"
    :close-on-press-escape="!busy"
    @update:model-value="draft = undefined"
  >
    <form v-if="draft" @submit.prevent="save">
      <template v-if="draft.action === 'create'">
        <label
          >{{ t("username")
          }}<ElInput
            v-model="draft.username"
            required
            maxlength="64"
            autocomplete="off"
            @input="
              draft.confirmUsername = '';
              draft.confirmed = false;
            "
        /></label>
        <label
          >{{ t("next")
          }}<ElInput
            v-model="draft.newPassword"
            required
            type="password"
            autocomplete="new-password"
        /></label>
      </template>
      <strong v-else>{{ t(draft.role) }} · {{ draft.username }}</strong>
      <template v-if="strong || draft.action !== 'create'">
        <p>
          {{ t("scope") }}
          {{
            t(
              draft.action === "switch"
                ? draft.role === "reader"
                  ? "promote"
                  : "demote"
                : {
                    create: "grant",
                    delete: "permanent",
                    enable: "restoreAccess",
                    disable: "interrupt",
                  }[draft.action],
            )
          }}
        </p>
        <template v-if="strong">
          <label
            >{{ t("repeat", { name: draft.username })
            }}<ElInput
              v-model="draft.confirmUsername"
              required
              autocomplete="off"
          /></label>
          <label
            >{{ t("password")
            }}<ElInput
              v-model="draft.password"
              required
              type="password"
              autocomplete="current-password"
          /></label>
        </template>
        <label
          ><input v-model="draft.confirmed" type="checkbox" required />{{
            t("confirm")
          }}</label
        >
      </template>
      <p v-if="failure" role="alert">{{ t(failure) }}</p>
      <div>
        <ElButton :disabled="busy" @click="draft = undefined">{{
          t("cancel")
        }}</ElButton>
        <ElButton native-type="submit" :loading="busy" type="primary">{{
          t(operation)
        }}</ElButton>
      </div>
    </form>
  </ElDialog>
</template>
<style scoped>
form {
  display: grid;
  gap: 16px;
  overflow-wrap: anywhere;
}
p {
  margin: 0;
}
[role="alert"] {
  color: var(--el-color-danger);
}
</style>
