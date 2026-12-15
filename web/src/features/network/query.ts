import { useQuery } from "@tanstack/vue-query";
import { ApiError, request } from "../../api";
import type { paths } from "../../openapi";
type Endpoint = "/api/network" | "/api/network/listeners";
export function useNetwork<T extends Endpoint>(path: T) {
  type Data =
    paths[T]["get"]["responses"][200]["content"]["application/json"]["data"];
  return useQuery({
    queryKey: [path],
    queryFn: ({ signal }) => request<Data>(path.slice(5), { signal }),
    retry: false,
    gcTime: 0,
    refetchInterval: 5000,
  });
}
export function problem(error: unknown, fallback: string) {
  if (error instanceof ApiError) {
    switch (error.status) {
      case 0:
        return "offline";
      case 401:
        return "unauthorized";
      case 403:
        return "forbidden";
      case 404:
        return "not_found";
    }
  }
  return fallback;
}
