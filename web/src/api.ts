import type { paths } from "./openapi";
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    readonly report?: paths["/api/tasks/editor"]["post"]["responses"]["default"]["content"]["application/json"]["error"]["report"],
  ) {
    super(code);
  }
}
export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch("/api/" + path, init).catch(() => {
    throw new ApiError(0, "offline");
  });
  const body = await res.json().catch(() => null);
  if (!res.ok || !body || typeof body !== "object" || !("data" in body))
    throw new ApiError(
      res.status,
      body?.error?.code ?? "invalid_response",
      body?.error?.report,
    );
  return body.data;
}
