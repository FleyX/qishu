import { afterEach, expect, it, vi } from "vitest";
import { saveFile } from "../../api";

afterEach(() => vi.unstubAllGlobals());

it.each(["short", "long", "cancel", "wrongLength", "complete", "empty"])(
  "only commits a verified download: %s",
  async (mode) => {
    const c = new AbortController();
    const writer = {
      write: vi.fn(),
      abort: vi.fn(async () => {}),
      close: vi.fn(),
    };
    const file = {
      createWritable: vi.fn(async () => writer),
    } as unknown as FileSystemFileHandle;
    const size = mode === "empty" ? 0 : 3;
    const body =
      mode === "short" ? "ab" : mode === "long" ? "abcd" : size ? "abc" : "";
    vi.stubGlobal(
      "fetch",
      async () =>
        new Response(body, {
          headers: {
            "Content-Type": "application/octet-stream",
            "Content-Length": mode === "wrongLength" ? "4" : String(size),
          },
        }),
    );
    const work = saveFile(file, size, {}, c.signal, () => {
      if (mode === "cancel") c.abort();
    });
    if (mode === "complete" || mode === "empty") {
      await work;
      expect(writer.close).toHaveBeenCalledOnce();
    } else {
      await expect(work).rejects.toThrow();
      expect(writer.close).not.toHaveBeenCalled();
      if (mode === "wrongLength")
        expect(file.createWritable).not.toHaveBeenCalled();
      else expect(writer.abort).toHaveBeenCalledOnce();
    }
  },
);
