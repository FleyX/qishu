// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { i18n } from "../../i18n";
import TextEditor from "./TextEditor.vue";

it.each(["ok", "space"])(
  "keeps the draft across conflict cancellation and handles save-as result %s without credentials",
  async (result) => {
    const calls: Record<string, unknown>[] = [];
    vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "token" } });
      const q = JSON.parse(String(init.body));
      calls.push(q);
      const data =
        q.action === "openText"
          ? { code: "ok", identity: "a", version: "v", text: "\ufeffone\r\n" }
          : q.action === "saveText"
            ? {
                code: "conflict",
                identity: "b",
                version: "w",
                text: "two",
                ticket: "overwrite",
              }
            : q.confirmed
              ? { code: result }
              : { code: "preview", ticket: "copy" };
      return Response.json({ data });
    });
    const view = mount(TextEditor, {
      props: {
        source: {
          action: "openText",
          path: "/data/docs",
          relative: "test.js",
          identity: "a",
          revision: "grant",
        },
      },
      global: {
        plugins: [i18n],
        stubs: { ElDialog: { template: "<div><slot/></div>" } },
      },
    });
    try {
      await flushPromises();
      await view.findAll(".tools button")[1]!.trigger("click");
      await flushPromises();
      expect(calls[1]?.draft).toBe("one\n");
      expect(view.text()).toContain("two");
      await view.get("form button").trigger("click");
      expect(view.get(".cm-content").text()).toContain("one");
      await view.get(".tools input").setValue("copy.js");
      await view.findAll(".tools button").at(-1)!.trigger("click");
      await flushPromises();
      await view.get("form").trigger("submit");
      await flushPromises();
      expect(calls[3]).toMatchObject({
        action: "saveTextAs",
        draft: "one\n",
        destination: "copy.js",
        ticket: "copy",
        confirmed: true,
      });
      expect(calls[3]).not.toHaveProperty("password");
      if (result === "ok") expect(view.emitted("saved")).toHaveLength(1);
      else {
        expect(view.emitted("saved")).toBeUndefined();
        expect(view.get(".cm-content").text()).toContain("one");
        expect(view.get(".cm-content").attributes("contenteditable")).toBe(
          "true",
        );
      }
    } finally {
      view.unmount();
      vi.unstubAllGlobals();
    }
  },
);

it.each([401, 403])(
  "retains the draft on failed reauthentication and reports uncertain save after %s",
  async (status) => {
    let attempts = 0;
    vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "token" } });
      const q = JSON.parse(String(init.body));
      if (q.confirmed && ++attempts > 1)
        return Response.json({ error: { code: "unauthorized" } }, { status });
      const action = q.action;
      if (action === "overwriteText")
        return Response.json(
          { error: { code: "invalid_credentials" } },
          { status: 401 },
        );
      const data =
        action === "openText"
          ? { code: "ok", identity: "a", version: "v", text: "draft" }
          : {
              code: "conflict",
              identity: "b",
              version: "w",
              text: "disk",
              ticket: "overwrite",
            };
      return Response.json({ data });
    });
    const view = mount(TextEditor, {
      props: {
        source: {
          action: "openText",
          path: "/data/docs",
          relative: "note",
          identity: "a",
          revision: "grant",
        },
      },
      global: {
        plugins: [i18n],
        stubs: { ElDialog: { template: "<div><slot/></div>" } },
      },
    });
    try {
      await flushPromises();
      await view.findAll(".tools button")[1]!.trigger("click");
      await flushPromises();
      await view.findAll("form input")[0]!.setValue("/data/docs/note");
      await view.findAll("form input")[1]!.setValue("synthetic");
      await view.get("form").trigger("submit");
      await flushPromises();
      expect(view.emitted("denied")).toBeUndefined();
      expect(view.get(".cm-content").text()).toContain("draft");
      expect(view.find("input[type=password]").exists()).toBe(false);
      await view.findAll(".tools button")[1]!.trigger("click");
      await flushPromises();
      expect(view.text()).toMatch(/文件已变更|File changed/i);
      await view.findAll("form input")[0]!.setValue("/data/docs/note");
      await view.findAll("form input")[1]!.setValue("synthetic");
      await view.get("form").trigger("submit");
      await flushPromises();
      expect(view.emitted("denied")).toEqual([[true]]);
    } finally {
      view.unmount();
      vi.unstubAllGlobals();
    }
  },
);
