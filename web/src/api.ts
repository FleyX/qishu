import type { paths } from "./openapi";
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    readonly report?: paths["/api/tasks/editor"]["post"]["responses"]["default"]["content"]["application/json"]["error"]["report"],
    readonly mounts?: paths["/api/mounts"]["post"]["responses"]["default"]["content"]["application/json"]["error"]["mounts"],
  ) {
    super(code);
  }
}
export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  return receive<T>(path, init, false);
}
export function download(path: string, init: RequestInit) {
  return receive<Blob>(path, init, true);
}
async function receive<T>(
  path: string,
  init: RequestInit | undefined,
  binary: boolean,
): Promise<T> {
  const res = await fetch("/api/" + path, init).catch(() => {
    throw new ApiError(0, "offline");
  });
  if (
    binary &&
    res.ok &&
    res.headers.get("Content-Type") === "application/octet-stream"
  ) {
    const blob = await res.blob();
    if (!blob.size || blob.size !== Number(res.headers.get("Content-Length")))
      throw new ApiError(res.status, "invalid_response");
    return blob as T;
  }
  const body = await res.json().catch(() => null);
  if (!res.ok || !body || typeof body !== "object" || !("data" in body))
    throw new ApiError(
      res.status,
      body?.error?.code ?? "invalid_response",
      body?.error?.report,
      body?.error?.mounts,
    );
  if (binary)
    throw new ApiError(
      res.status,
      body.data?.checked === false ? "backup_bad" : "invalid_response",
    );
  return body.data;
}
