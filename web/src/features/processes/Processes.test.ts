// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import type { paths } from "../../openapi";
import { expectTypeOf, afterEach, it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import Processes from "./Processes.vue";
it("declares process conflict codes", () => {
  type Conflict =
    paths["/api/processes"]["post"]["responses"][409]["content"]["application/json"];
  expectTypeOf<Conflict["error"]["code"]>().toEqualTypeOf<
    "unsafe" | "changed"
  >();
});
afterEach(() => vi.unstubAllGlobals());
it("filters resources and clears a pending forced termination on downgrade", async () => {
  const calls: string[] = [];
  vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "token" } });
    const q = JSON.parse(String(init.body));
    calls.push(q.action);
    const rows = [
      {
        pid: 42,
        start: 10,
        name: "synthetic",
        user: "tester",
        cpu: 20,
        rss: 1048576,
        allowed: true,
        identity: "digest",
      },
      { pid: 43, name: "other", user: "guest", cpu: 5, rss: 2097152 },
    ];
    const data =
      q.action === "list"
        ? { code: "partial", rows }
        : q.action === "summary"
          ? { code: "ok", rows: [{ cpu: 11, rss: 1048576 }] }
          : { code: q.confirmed ? "running" : "ok", ticket: "preview" };
    return Response.json({ data });
  });
  const w = mount(Processes, {
    props: { admin: true },
    global: {
      plugins: [i18n],
      stubs: {
        RouterLink: true,
        ElDrawer: { template: "<div><slot/></div>" },
        ElDialog: { template: '<div><slot/><slot name="footer"/></div>' },
      },
    },
  });
  await flushPromises();
  const inputs = w.findAll("input");
  for (const value of ["42", "tester", "synthetic"]) {
    await inputs[0]!.setValue(value);
    expect(w.text()).toContain("synthetic");
    expect(w.text()).not.toContain("other");
  }
  await inputs[0]!.setValue("");
  await inputs[1]!.setValue("10");
  expect(w.text()).not.toContain("other");
  await inputs[2]!.setValue("2");
  expect(w.text()).not.toContain("synthetic");
  await inputs[2]!.setValue("");
  await w
    .findAll("button")
    .find((b) => b.text() === "synthetic")!
    .trigger("click");
  await w.get("article button").trigger("click");
  await flushPromises();
  await w.findAll("article button").at(-1)!.trigger("click");
  await flushPromises();
  await w.get("input[type=password]").setValue("secret");
  expect(
    w.findAll("article button").at(-1)!.attributes("disabled"),
  ).toBeDefined();
  await w.setProps({ admin: false });
  await flushPromises();
  expect(w.text()).not.toContain("synthetic");
  expect(w.text()).toContain("11.00");
  expect(w.find("article").exists()).toBe(false);
  expect(calls).toEqual(["list", "terminate", "terminate", "summary"]);
  w.unmount();
});
