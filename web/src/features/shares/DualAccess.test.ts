// @vitest-environment jsdom
import { mount } from "@vue/test-utils";
import { expect, it } from "vitest";
import { i18n } from "../../i18n";
import DualAccess from "./DualAccess.vue";
import { messages } from "./messages";

const status = {
  state: "managed" as const,
  service: "active" as const,
  entries: [],
  missing: [],
};
const share = {
  name: "books",
  path: "/srv/books",
  readers: "alice",
  writers: "+team",
  createMask: "0640",
  directoryMask: "0750",
  comment: "",
  inherit: false,
  browseable: false,
  readOnly: false,
};
const data = {
  code: "preview" as const,
  smb: status,
  nfs: status,
  shareRevision: "one",
  exportRevision: "two",
  shares: [
    share,
    { ...share, name: "more", inherit: true },
    { ...share, name: "other", path: "/srv/books/other" },
  ],
  exports: [
    {
      path: share.path,
      clients: [
        {
          address: "192.0.2.1",
          async: false,
          noRootSquash: false,
          writable: true,
        },
        {
          address: "192.0.2.2",
          async: true,
          noRootSquash: true,
          writable: false,
        },
      ],
    },
  ],
};
it.each(["zh-CN", "en"] as const)(
  "joins exact managed paths and distinguishes unavailable data (%s)",
  async (locale) => {
    const old = i18n.global.locale.value;
    i18n.global.locale.value = locale;
    const m = messages[locale];
    const page = mount(DualAccess, {
      props: { data: data },
      global: { plugins: [i18n] },
    });
    try {
      expect(page.get("summary").text()).toContain("books, more");
      expect(page.get("details").text()).not.toContain("other");
      expect(page.text()).toContain(m.dualRisk);
      for (const value of [
        "alice",
        "+team",
        "0640",
        m.inherit,
        "192.0.2.1 · rw · sync · root_squash",
        "192.0.2.2 · ro · async · no_root_squash",
      ])
        expect(page.text()).toContain(value);
      const current = page.props("data");
      await page.setProps({ peer: "smb", path: share.path });
      expect(page.get("details").attributes("open")).toBeDefined();
      expect(page.text()).toContain("alice");
      expect(page.text()).not.toContain("192.0.2.1");
      await page.setProps({ peer: "nfs" });
      expect(page.text()).not.toContain("alice");
      expect(page.text()).toContain("192.0.2.1");
      await page.setProps({
        peer: undefined,
        path: undefined,
        data: { ...current, exports: [] },
      });
      expect(page.text()).toContain(m.dualEmpty);
      await page.setProps({ data: { ...current, shareRevision: undefined } });
      expect(page.text()).toContain(m.dualUnknown);
      expect(page.text()).not.toContain("alice");
    } finally {
      page.unmount();
      i18n.global.locale.value = old;
    }
  },
);
