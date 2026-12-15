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
