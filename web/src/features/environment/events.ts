import { ref, watch, type Ref } from "vue";
import { useQueryClient } from "@tanstack/vue-query";
import { request, ApiError } from "../../api";
import type { paths } from "../../openapi";

type Topic =
  paths["/api/events"]["get"]["parameters"]["query"]["topic"][number];
export function useEvents(
  user: Ref<
    { username: string; role: string; observation?: boolean } | null | undefined
  >,
) {
  const client = useQueryClient();
  const disconnected = ref(false);
  watch(
    user,
    (identity, previous, cleanup) => {
      if (
        previous &&
        (previous.username !== identity?.username ||
          previous.role !== identity?.role ||
          previous.observation !== identity?.observation)
      ) {
        client.removeQueries({ predicate: (q) => q.queryKey[0] !== "session" });
      }
      disconnected.value = false;
      if (!identity || typeof EventSource === "undefined") return;
      const topics: Topic[] =
        identity.role === "admin"
          ? ["operations", "environment"]
          : ["environment"];
      let stream: EventSource;
      let retry: number | undefined;
      const controller = new AbortController();
      // 浏览器自动重连可能带上其他标签页的新 Cookie，重连前先只读核验身份。
      async function reconnect() {
        try {
          type User =
            paths["/api/session"]["get"]["responses"][200]["content"]["application/json"]["data"];
          const current = await request<User>("session?observe=true", {
            signal: controller.signal,
          });
          if (controller.signal.aborted) return;
          if (
            typeof current?.username !== "string" ||
            !current.username ||
            !["admin", "reader"].includes(current.role)
          )
            throw new Error();
          if (
            current.username !== identity?.username ||
            current.role !== identity.role ||
            current.observation !== identity.observation
          ) {
            client.setQueryData(["session"], current);
            return;
          }
          connect();
          // 同一入口切换监听也会断开事件流，补取待确认状态，保留正在编辑的草稿。
          if (current.role === "admin")
            await client.invalidateQueries({ queryKey: ["settings"] });
        } catch (e) {
          if (controller.signal.aborted) return;
          if (e instanceof ApiError && e.status === 401) {
            client.setQueryData(["session"], null);
            return;
          }
          retry = window.setTimeout(reconnect, 3000);
        }
      }
      function connect() {
        stream = new EventSource("/api/events?topic=" + topics.join("&topic="));
        stream.onerror = () => {
          disconnected.value = true;
          stream.close();
          retry = window.setTimeout(reconnect, 3000);
        };
        stream.onmessage = async ({ data }) => {
          if (!topics.includes(data)) return;
          disconnected.value = false;
          const filter = { queryKey: [data] };
          // 首次扫描不能被自动补取中断。等已有读取结束后再补取，避免沿用变更前的响应。
          if (client.isFetching(filter))
            await client.refetchQueries(filter, { cancelRefetch: false });
          if (controller.signal.aborted) return;
          await client.invalidateQueries(filter);
        };
      }
      connect();
      cleanup(() => {
        controller.abort();
        window.clearTimeout(retry);
        stream.close();
      });
    },
    { immediate: true },
  );
  return disconnected;
}
