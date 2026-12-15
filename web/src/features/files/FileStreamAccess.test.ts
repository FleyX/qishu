// @vitest-environment jsdom
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import FileTransfer from "./FileTransfer.vue";
import * as api from "../../api";

it.each([401, 403])(
  "reports uncertain upload after access loss %s",
  async (status) => {
    vi.stubGlobal("fetch", async (path: string) =>
      Response.json({
        data:
          path === "/api/csrf"
            ? { csrf: "token" }
            : { code: "preview", ticket: "once", destination: "note" },
      }),
    );
    const send = vi
      .spyOn(api, "sendFile")
      .mockRejectedValue(new api.ApiError(status, "forbidden"));
    const view = mount(FileTransfer, {
      props: {
        directory: { action: "browse", path: "/srv/data", relative: "child" },
        identity: "id",
      },
      global: {
        plugins: [i18n],
        stubs: {
          ElDialog: { template: '<div><slot/><slot name="footer"/></div>' },
        },
      },
    });
    try {
      view.vm.open();
      expect(view.text()).toMatch(/同名文件|Name conflict/);
      const input = view.get("input");
      Object.defineProperty(input.element, "files", {
        value: [new File(["abc"], "note")],
      });
      await input.trigger("change");
      for (let i = 0; i < 2; i++) {
        await view.get("button").trigger("click");
        await flushPromises();
      }
      expect(send).toHaveBeenCalledOnce();
      expect(view.emitted("lost")?.[0]?.[0]).toMatch(
        /核对目录和历史版本|directory and version history/,
      );
    } finally {
      view.unmount();
      send.mockRestore();
      vi.unstubAllGlobals();
    }
  },
);
