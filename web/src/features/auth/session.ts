import { computed, ref } from "vue";
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useRouter } from "vue-router";
import { request, ApiError } from "../../api";
import type { paths } from "../../openapi";

type Session = paths["/api/session"];
type User =
  Session["get"]["responses"][200]["content"]["application/json"]["data"];
type Login = Session["post"]["requestBody"]["content"]["application/json"];
type Change =
  paths["/api/password"]["post"]["requestBody"]["content"]["application/json"];
type Token =
  paths["/api/csrf"]["get"]["responses"][200]["content"]["application/json"]["data"];
type Status =
  Session["delete"]["responses"][200]["content"]["application/json"]["data"];

export function message(e: unknown) {
  return e instanceof ApiError &&
    [
      "invalid_request",
      "confirmation_required",
      "cannot_cancel",
      "scan_busy",
      "account_conflict",
      "last_admin",
      "invalid_credentials",
      "unauthorized",
      "forbidden",
      "not_found",
      "offline",
      "rate_limited",
      "unavailable",
    ].includes(e.code)
    ? e.code
    : "invalid_response";
}

export function useSession() {
  const router = useRouter();
  const client = useQueryClient();
  const queryKey = ["session"];
  const { data, error, isPending, refetch } = useQuery({
    queryKey,
    retry: false,
    refetchOnReconnect: false,
    queryFn: async ({ signal }) => {
      try {
        const user = await request<User>("session", { signal });
        if (
          !user?.username ||
          typeof user.username !== "string" ||
          !["reader", "admin"].includes(user.role)
        )
          throw new Error();
        return user;
      } catch (e) {
        if (e instanceof ApiError && e.code === "unauthorized") return null;
        throw e;
      }
    },
  });
  const busy = ref(false),
    notice = ref("");
  async function submit(body?: Login | Change) {
    if (busy.value) return;
    busy.value = true;
    notice.value = "";
    const change = body && "newPassword" in body;
    try {
      const init = await write(body);
      await client.cancelQueries({ queryKey });
      if (body && !change) {
        const user = await request<User>("session", init);
        if (
          user?.username !== body.username ||
          !["reader", "admin"].includes(user.role)
        )
          throw new Error();
        client.setQueryData(queryKey, user);
      } else {
        const result = await request<Status>(
          change ? "password" : "session",
          init,
        );
        if (result?.status !== "ok") throw new Error();
        client.setQueryData(queryKey, null);
        if (change) notice.value = "changed";
        await router.replace("/");
      }
    } catch (e) {
      notice.value = message(e);
      if (change && notice.value === "invalid_credentials")
        notice.value = "wrong_current_password";
      if (notice.value === "unauthorized") client.setQueryData(queryKey, null);
    } finally {
      busy.value = false;
    }
  }
  return {
    user: computed(() => (error.value ? null : data.value)),
    failure: computed(() => (error.value ? message(error.value) : "")),
    isPending,
    refetch,
    busy,
    notice,
    submit,
  };
}

export async function write(body?: object, signal?: AbortSignal) {
  const { csrf } = await request<Token>("csrf", { signal });
  if (!csrf) throw new Error();
  return {
    method: body ? "POST" : "DELETE",
    headers: { "X-CSRF-Token": csrf, "Content-Type": "application/json" },
    body: JSON.stringify(body),
  };
}
