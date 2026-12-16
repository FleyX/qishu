// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Files from "./Files.vue";

it("drops a pending directory response when administrator access is lost", async () => {
  let finish!: (r: Response) => void;
  const pending = new Promise<Response>((resolve) => {
    finish = resolve;
  });
  const request = vi.fn(async (path: string): Promise<Response> => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "token" } });
    if (request.mock.calls.length === 2)
      return Response.json({
        data: {
          code: "ok",
          roots: [
            {
              path: "/data/docs",
              revision: "test",
              user: "owner",
              group: "team",
              mode: "0750",
              fileMode: "0640",
            },
          ],
        },
      });
    return pending;
  });
  vi.stubGlobal("fetch", request);
  const view = mount(Files, {
    props: { admin: false },
    global: { plugins: [i18n] },
  });
  try {
    expect(request).not.toHaveBeenCalled();
    await view.setProps({ admin: true });
    await flushPromises();
    await view.get(".root button").trigger("click");
    await flushPromises();
    expect(request).toHaveBeenCalledTimes(4);
    expect(view.find('[role="status"]').exists()).toBe(true);
    await view.setProps({ admin: false });
    finish(
      Response.json({ data: { code: "ok", entries: [{ name: "secret" }] } }),
    );
    await flushPromises();
    expect(view.text()).not.toContain("secret");
    expect(view.text()).not.toContain("/data/docs");
    expect(view.get('[role="alert"]').text()).toBeTruthy();
  } finally {
    view.unmount();
    vi.unstubAllGlobals();
  }
});

it("binds creation to the listed parent, grant revision and single preview", async () => {
  const calls: Record<string, unknown>[] = [];
  vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "token" } });
    const q = JSON.parse(String(init.body));
    calls.push(q);
    const data =
      q.action === "roots"
        ? {
            code: "ok",
            roots: [
              {
                path: "/data/docs",
                revision: "version",
                mode: "0750",
                fileMode: "0640",
                user: "owner",
                group: "team",
              },
            ],
          }
        : q.action === "browse"
          ? { code: "ok", identity: "parent" }
          : q.confirmed
            ? { code: "ok" }
            : {
                code: "preview",
                ticket: "once",
                next: { uid: 1001, gid: 1002, mode: "0640" },
              };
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
    await view.get("header:nth-of-type(2) + div button").trigger("click");
    await view.get("form input").setValue("note");
    await view.get("form").trigger("submit");
    await flushPromises();
    const expected = {
      action: "newFile",
      path: "/data/docs",
      revision: "version",
      relative: "",
      identity: "parent",
      destination: "note",
    };
    expect(calls.at(-1)).toEqual(expected);
    await view.get("form").trigger("submit");
    await flushPromises();
    expect(calls.at(-1)).toEqual({
      ...expected,
      ticket: "once",
      confirmed: true,
    });
    expect(view.find("form").exists()).toBe(false);
  } finally {
    view.unmount();
    vi.unstubAllGlobals();
  }
});

it("requires fresh wake consent, aborts search and clears results on denial", async () => {
  let signal: AbortSignal | undefined;
  let finish!: (r: Response) => void;
  const queries: unknown[] = [];
  vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "token" } });
    const q = JSON.parse(String(init.body));
    if (q.action === "roots")
      return Response.json({
        data: {
          code: "ok",
          roots: [{ path: "/data/docs", revision: "version" }],
        },
      });
    if (q.action === "browse")
      return Response.json({ data: { code: "ok", identity: "parent" } });
    queries.push(q);
    signal = init.signal!;
    if (queries.length === 1)
      return new Promise<Response>((resolve) => {
        finish = resolve;
      });
    if (queries.length === 2)
      return Response.json({
        data: {
          code: "ok",
          entries: [{ name: "sub/note", kind: "file", size: 1, modified: 0 }],
        },
      });
    return Response.json({ error: { code: "forbidden" } }, { status: 403 });
  });
  const view = mount(Files, {
    props: { admin: true },
    global: { plugins: [i18n] },
  });
  try {
    await flushPromises();
    await view.get(".root button").trigger("click");
    await flushPromises();
    await view.get("button[aria-expanded]").trigger("click");
    const form = view.get(".search");
    await form.get("input[type=text]").setValue("note");
    await form.trigger("submit");
    expect(queries).toHaveLength(0);
    async function submit() {
      await form.get("input[type=checkbox]").setValue(true);
      await form.trigger("submit");
      await flushPromises();
    }
    await submit();
    expect(queries[0]).toEqual({
      action: "search",
      path: "/data/docs",
      revision: "version",
      identity: "parent",
      confirmed: true,
      filter: { name: "note" },
    });
    expect(form.find("[role=status]").exists()).toBe(true);
    await form.get("button[type=button]").trigger("click");
    expect(signal?.aborted).toBe(true);
    finish(
      Response.json({ data: { code: "ok", entries: [{ name: "late" }] } }),
    );
    await flushPromises();
    expect(view.text()).not.toContain("late");
    await submit();
    expect(view.text()).toContain("sub/note");
    await form.trigger("submit");
    expect(queries).toHaveLength(2);
    await submit();
    expect(view.text()).not.toContain("/data/docs");
    expect(view.text()).not.toContain("sub/note");
  } finally {
    view.unmount();
    vi.unstubAllGlobals();
  }
});

it.each(["zh-CN", "en"] as const)(
  "binds permanent removal to the selected archive copy in %s",
  async (locale) => {
    const old = i18n.global.locale.value;
    i18n.global.locale.value = locale;
    const calls: Record<string, unknown>[] = [];
    vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
      if (path === "/api/csrf")
        return Response.json({ data: { csrf: "token" } });
      const q = JSON.parse(String(init.body));
      calls.push(q);
      const data =
        q.action === "roots"
          ? { code: "ok", roots: [{ path: "/data/docs", revision: "r" }] }
          : q.action === "archive"
            ? {
                code: "ok",
                archive: {
                  days: 30,
                  versions: 20,
                  trashBytes: 42,
                  historyBytes: 0,
                  count: 1,
                  selected: 0,
                  records: [
                    {
                      id: "copy",
                      relative: "saved",
                      size: 42,
                      created: 1000,
                      history: false,
                    },
                  ],
                },
              }
            : q.confirmed
              ? { code: "ok" }
              : { code: "preview", ticket: "once", archive: { selected: 1 } };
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
      await view.findAll(".root button")[1]!.trigger("click");
      await flushPromises();
      expect(view.text()).toContain(locale === "en" ? "42 bytes" : "42 字节");
      expect(view.text()).toContain("saved");
      await view
        .get("section section .root button:last-child")
        .trigger("click");
      await view.get("form").trigger("submit");
      await flushPromises();
      expect(calls.at(-1)).toEqual({
        action: "purge",
        path: "/data/docs",
        revision: "r",
        relative: "saved",
        record: "copy",
      });
      await view.get("form input").setValue("/data/docs/saved");
      await view.get("form input[type=password]").setValue("synthetic");
      await view.get("form").trigger("submit");
      await flushPromises();
      expect(calls.at(-1)).toMatchObject({
        confirmed: true,
        ticket: "once",
        record: "copy",
        confirm: "/data/docs/saved",
        password: "synthetic",
      });
      expect(view.text()).not.toContain("saved");
    } finally {
      view.unmount();
      i18n.global.locale.value = old;
      vi.unstubAllGlobals();
    }
  },
);

it("filters only the current server page and never enables traversal of links", async () => {
  const calls: Record<string, unknown>[] = [];
  vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "test" } });
    const q = JSON.parse(String(init.body));
    calls.push(q);
    return Response.json({
      data:
        q.action === "roots"
          ? { code: "ok", roots: [{ path: "/srv/test", revision: "test" }] }
          : {
              code: "ok",
              more: !q.offset,
              entries: q.offset
                ? [{ kind: "file", name: "second" }]
                : [
                    { kind: "link", name: "note-link" },
                    { kind: "file", name: "note" },
                    { kind: "directory", name: "folder" },
                  ],
            },
    });
  });
  const view = mount(Files, {
    props: { admin: true },
    global: { plugins: [i18n] },
  });
  try {
    await flushPromises();
    await view.get(".root button").trigger("click");
    await flushPromises();
    await view.get("input[type=search]").setValue("NOTE");
    expect(view.findAll("tbody tr")).toHaveLength(2);
    await view.get("select").setValue("link");
    expect(view.findAll("tbody tr")).toHaveLength(1);
    expect(view.get("tbody").text()).toContain("note-link");
    expect(view.find("tbody button").exists()).toBe(false);
    expect(calls).toHaveLength(2);
    await view.get("header:nth-of-type(2) button").trigger("click");
    await flushPromises();
    expect(calls.at(-1)).toMatchObject({ action: "browse", offset: 100 });
    expect(view.get("tbody").text()).toContain("second");
    expect(view.get<HTMLInputElement>("input[type=search]").element.value).toBe(
      "",
    );
  } finally {
    view.unmount();
    vi.unstubAllGlobals();
  }
});
