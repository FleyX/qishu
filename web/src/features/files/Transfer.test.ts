// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Files from "./Files.vue";

it.each(["abort", "disconnect", "broken", "invalid", "denied", 401, 403])(
  "checks both locations after %s",
  async (failure) => {
    const calls: Record<string, unknown>[] = [];
    let signal: AbortSignal | null | undefined;
    vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "token" } });
      const q = JSON.parse(String(init.body));
      calls.push(q);
      if (q.confirmed) {
        if (typeof failure === "number")
          return new Response(null, { status: failure });
        if (failure === "disconnect") throw new Error("offline");
        if (failure === "broken") return new Response("{");
        if (failure === "invalid")
          return Response.json({ data: { code: "preview", ticket: "again" } });
        signal = init.signal;
        return new Promise<Response>((_, reject) =>
          init.signal?.addEventListener("abort", () =>
            reject(new Error("cancelled")),
          ),
        );
      }
      const data =
        q.action === "roots"
          ? {
              code: "ok",
              roots: ["one", "two"].map((revision) => ({
                revision,
                path: "/srv/" + revision,
              })),
            }
          : q.action === "browse"
            ? {
                code: "ok",
                entries: [
                  {
                    kind: "file",
                    name: "note",
                    identity: "source",
                    modified: 1,
                  },
                ],
              }
            : { code: "preview", ticket: "once" };
      return Response.json({ data });
    });
    const view = mount(Files, {
      props: { admin: true },
      global: {
        plugins: [i18n],
        stubs: { ElDialog: { template: "<div><slot/></div>" } },
      },
    });
    try {
      await flushPromises();
      await view.get(".root button").trigger("click");
      await flushPromises();
      await view
        .findAll("tbody button")
        .find((b) => ["复制", "Copy"].includes(b.text()))!
        .trigger("click");
      await view.get("form select").setValue("/srv/two");
      await view.get("form").trigger("submit");
      await flushPromises();
      const expected = {
        action: "copy",
        path: "/srv/one",
        revision: "one",
        identity: "source",
        relative: "note",
        destinationRoot: "/srv/two",
        destinationRevision: "two",
        destination: "note",
      };
      expect(calls.at(-1)).toEqual(expected);
      expect(view.get("form select").attributes("disabled")).toBeDefined();
      await view.get("form").trigger("submit");
      await flushPromises();
      expect(calls.at(-1)).toEqual({
        ...expected,
        confirmed: true,
        ticket: "once",
      });
      if (failure === "denied") await view.setProps({ admin: false });
      if (failure === "abort") await view.get("form button").trigger("click");
      await flushPromises();
      if (signal) expect(signal?.aborted).toBe(true);
      expect(view.get('[role="alert"]').text()).toMatch(
        /勿直接重试|Do not retry/,
      );
      expect(view.text()).not.toMatch(/srv|note/);
      expect(calls.filter((q) => q.confirmed)).toHaveLength(1);
    } finally {
      view.unmount();
      vi.unstubAllGlobals();
    }
  },
);
