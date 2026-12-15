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

// 文件传输独立于小型备份的 Blob 下载。上传用浏览器原生进度，下载逐块等待本地落盘。
export function sendFile(
  file: File,
  headers: Record<string, string>,
  signal: AbortSignal,
  progress: (n: number) => void,
) {
  return new Promise<string>((resolve, reject) => {
    signal.throwIfAborted();
    const xhr = new XMLHttpRequest();
    xhr.open("POST", "/api/transfer");
    for (const [k, v] of Object.entries(headers)) xhr.setRequestHeader(k, v);
    xhr.responseType = "json";
    xhr.upload.onprogress = (e) => progress(e.loaded);
    const abort = () => xhr.abort();
    signal.addEventListener("abort", abort, { once: true });
    xhr.onloadend = () => signal.removeEventListener("abort", abort);
    xhr.onerror = xhr.onabort = () => reject(new ApiError(0, "offline"));
    xhr.onload = () => {
      if (xhr.status !== 200 || !xhr.response?.data?.code)
        reject(
          new ApiError(
            xhr.status,
            xhr.response?.error?.code ?? "invalid_response",
          ),
        );
      else resolve(xhr.response.data.code);
    };
    xhr.send(file);
  });
}
export async function saveFile(
  handle: FileSystemFileHandle,
  size: number,
  headers: Record<string, string>,
  signal: AbortSignal,
  progress: (n: number) => void,
) {
  const res = await fetch("/api/transfer", {
    method: "POST",
    headers,
    signal,
    redirect: "error",
  });
  if (
    res.status !== 200 ||
    !res.body ||
    res.headers.get("Content-Type") !== "application/octet-stream" ||
    res.headers.get("Content-Length") !== String(size)
  ) {
    await res.body?.cancel();
    throw new ApiError(res.status, "invalid_response");
  }
  const writer = await handle.createWritable();
  try {
    const reader = res.body.getReader();
    let n = 0;
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      n += value.byteLength;
      if (n > size) throw new Error();
      signal.throwIfAborted();
      await writer.write(value);
      progress(n);
    }
    signal.throwIfAborted();
    if (n !== size) throw new Error();
    await writer.close();
  } catch (e) {
    await writer.abort().catch(() => {});
    throw e;
  }
}
