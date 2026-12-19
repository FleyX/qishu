// @vitest-environment jsdom
import { VueQueryPlugin } from "@tanstack/vue-query";
import { mount, flushPromises } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import { i18n } from "../../i18n";
import ReplicaEditor from "./ReplicaEditor.vue";
import Replication from "./Replication.vue";

it("requires an explicit action, clears confirmation on cancel", async () => {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const locale = i18n.global.locale.value;
  const page = mount(ReplicaEditor, {
    global: { plugins: [i18n, VueQueryPlugin] },
  });
  const reply = (data: object) =>
    fetch
      .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
      .mockResolvedValueOnce(Response.json({ data }));
  const plan = {
    draft: { revision: "ticket" },
    replication: [
      {
        source: "a/data",
        target: "b/copy",
        point: "s",
        baseline: "old",
        mode: "resume",
        guid: "123",
      },
    ],
  };
  const click = async (index: number) => {
    await page.findAll("button")[index]!.trigger("click");
    await flushPromises();
  };
  const body = () => JSON.parse(fetch.mock.calls.at(-1)![1].body);
  try {
    await page.findAll("input")[0]!.setValue("a/data");
    await page.findAll("input")[1]!.setValue("b/copy");
    expect(fetch).not.toHaveBeenCalled();
    reply(plan);
    await click(1);
    expect(body()).toMatchObject({
      action: "previewReplication",
      confirmed: false,
    });
    expect(page.text()).toContain("123");
    await click(0);
    expect(fetch).toHaveBeenCalledTimes(2);
    i18n.global.locale.value = "en";
    reply(plan);
    await click(1);
    expect(page.text()).toContain("Resume");
    reply({ code: "ok" });
    await click(1);
    expect(body()).toMatchObject({
      action: "runReplication",
      draft: { revision: "ticket" },
      confirmed: true,
    });
    expect(page.emitted("saved")).toEqual([["repQueued"]]);
  } finally {
    page.unmount();
    i18n.global.locale.value = locale;
    vi.unstubAllGlobals();
  }
});

it("separates pending, empty and conflicting inventories", async () => {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const page = mount(ReplicaEditor, {
    global: { plugins: [i18n, VueQueryPlugin] },
  });
  try {
    fetch
      .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
      .mockResolvedValueOnce(
        Response.json({
          data: {
            code: "ok",
            replicaBlocked: true,
            replicaFailure: 1800000000000,
          },
        }),
      );
    await page.get("button").trigger("click");
    await flushPromises();
    expect(page.text()).toContain(
      i18n.global.t("repFailed", {
        at: new Date(1800000000000).toLocaleString(),
      }),
    );
    expect(page.get("[role=status]").text()).toBe(i18n.global.t("repConflict"));
    expect(page.find("table").exists()).toBe(false);
    for (const conflict of [false, true]) {
      let complete!: (r: Response) => void;
      fetch
        .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
        .mockReturnValueOnce(
          new Promise<Response>((resolve) => {
            complete = resolve;
          }),
        );
      await page.get("button").trigger("click");
      await flushPromises();
      expect(page.get("[role=status]").text()).toBe(i18n.global.t("repBusy"));
      complete(
        conflict
          ? Response.json(
              { error: { code: "editor_conflict" } },
              { status: 409 },
            )
          : Response.json({ data: { code: "ok" } }),
      );
      await flushPromises();
      expect(page.get("[role=status]").text()).toBe(
        i18n.global.t(conflict ? "repConflict" : "repEmpty"),
      );
      expect(page.find("table").exists()).toBe(false);
    }
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});

it.each(["push", "pull"])(
  "binds the SSH peer and %s direction to the preview",
  async (direction) => {
    const fetch = vi.fn();
    vi.stubGlobal("fetch", fetch);
    const page = mount(ReplicaEditor, {
      global: { plugins: [i18n, VueQueryPlugin] },
    });
    try {
      await page.get("select").setValue(direction);
      await page.get(".replica > label input").setValue("vault");
      expect(fetch).not.toHaveBeenCalled();
      fetch
        .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
        .mockResolvedValueOnce(Response.json({ data: { code: "ok" } }));
      await page.findAll("button")[1]!.trigger("click");
      await flushPromises();
      expect(
        JSON.parse(fetch.mock.calls.at(-1)![1].body).replication,
      ).toMatchObject({ direction, peer: "vault" });
      expect(page.get("[role=status]").text()).toBe(i18n.global.t("repEmpty"));
    } finally {
      page.unmount();
      vi.unstubAllGlobals();
    }
  },
);

it("binds candidate creation to the remote target and consumes the preview once", async () => {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const page = mount(ReplicaEditor, {
    props: { credentials: true },
    global: { plugins: [i18n, VueQueryPlugin] },
  });
  const reply = (data: object) =>
    fetch
      .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
      .mockResolvedValueOnce(Response.json({ data }));
  const click = async () => {
    await page.findAll(".credential button").at(-1)!.trigger("click");
    await flushPromises();
  };
  try {
    await page.get("select").setValue("push");
    await page.get(".replica > label input").setValue("vault");
    await page.findAll(".replica > label input")[1]!.setValue("b/copy");
    await page.get(".credential input").setValue("synthetic");
    reply({ draft: { revision: "discard" } });
    await click();
    await page.get(".replica > label input").setValue("other");
    expect(page.get<HTMLInputElement>(".credential input").element.value).toBe(
      "",
    );
    expect(page.findAll(".credential button")).toHaveLength(1);
    await page.get(".replica > label input").setValue("vault");
    fetch.mockClear();
    reply({ draft: { revision: "first" } });
    await click();
    await page.get(".credential button").trigger("click");
    expect(fetch).toHaveBeenCalledTimes(2);
    reply({ draft: { revision: "second" } });
    await click();
    reply({ authorization: "restrict,command=synthetic" });
    await click();
    expect(JSON.parse(fetch.mock.calls.at(-1)![1].body)).toMatchObject({
      action: "applyCredential",
      confirmed: true,
      draft: { revision: "second" },
      credential: {
        operation: "create",
        name: "vault",
        dataset: "b/copy",
        direction: "push",
      },
    });
    expect(page.get("textarea").element.value).toBe(
      "restrict,command=synthetic",
    );
    await page.get(".credential select").setValue("activate");
    expect(page.find("textarea").exists()).toBe(false);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});

type EditorError =
  import("../../openapi").paths["/api/tasks/editor"]["post"]["responses"]["default"]["content"]["application/json"]["error"]["code"];
it.each([
  "editor_peer_identity",
  "editor_peer_denied",
  "editor_peer_unavailable",
  "editor_unknown",
] satisfies EditorError[])("reports %s for SSH credentials", async (code) => {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const page = mount(ReplicaEditor, {
    props: { credentials: true },
    global: { plugins: [i18n, VueQueryPlugin] },
  });
  try {
    await page.get("select").setValue("push");
    await page.get(".replica > label input").setValue("vault");
    await page.get(".credential select").setValue("activate");
    for (const reply of [
      Response.json({ data: { draft: { revision: "ticket" } } }),
      Response.json(
        { error: { code } },
        { status: code === "editor_unknown" ? 503 : 400 },
      ),
    ]) {
      fetch
        .mockResolvedValueOnce(Response.json({ data: { csrf: "test" } }))
        .mockResolvedValueOnce(reply);
      await page.findAll(".credential button").at(-1)!.trigger("click");
      await flushPromises();
    }
    expect(page.get(".credential [role=status]").text()).toBe(
      i18n.global.t(code === "editor_unknown" ? "keyUnknown" : code),
    );
    expect(page.findAll(".credential button")).toHaveLength(1);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});

it("lists real schedules, clears credentials and discards the list on loss of access", async () => {
  const row = {
    timer: "qishu-replica_demo.timer",
    calendar: "daily",
    source: "remote/source",
    target: "backup/copy",
    direction: "pull",
    peer: "vault",
    recursive: false,
    window: "",
    success: "",
    version: "old",
  };
  const fetch = vi.fn(async (path: string, init?: RequestInit) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "test" } });
    const body = JSON.parse(String(init?.body));
    if (body.action === "listReplication")
      return Response.json({
        data: { code: "ok", replicaTasks: [row], replicaPartial: true },
      });
    if (body.action === "previewReplication")
      return Response.json({
        data: {
          draft: { revision: "ticket" },
          replication: [{ ...row, mode: "verified", guid: "123" }],
        },
      });
    return Response.json({ error: { code: "forbidden" } }, { status: 403 });
  });
  vi.stubGlobal("fetch", fetch);
  const page = mount(Replication, {
    props: { admin: true },
    global: {
      plugins: [i18n],
      stubs: {
        TransferRuns: true,
        ElDialog: {
          props: ["modelValue"],
          template:
            '<div v-if="modelValue"><slot/><footer><slot name="footer"/></footer></div>',
        },
      },
    },
  });
  try {
    await flushPromises();
    expect(page.text()).toContain(row.timer);
    expect(page.text()).toContain(i18n.global.t("poPartial"));
    expect(page.find(".replica").exists()).toBe(false);
    await page.get("tbody button").trigger("click");
    expect(page.get("select").element.value).toBe("pull");
    expect(page.get(".fields input").attributes("disabled")).toBeDefined();
    await page.get(".replica .el-button--primary").trigger("click");
    await flushPromises();
    await page.get("input[type=password]").setValue("synthetic");
    await page.get("footer button").trigger("click");
    await page.get("tbody button").trigger("click");
    expect(page.find("input[type=password]").exists()).toBe(false);
    await page.get(".replica .el-button--primary").trigger("click");
    await flushPromises();
    await page.get(".replica .el-button--primary").trigger("click");
    await flushPromises();
    expect(
      JSON.parse(String(fetch.mock.calls.at(-1)?.[1]?.body)),
    ).toMatchObject({
      version: "old",
      action: "scheduleReplication",
      password: "",
      draft: { revision: "ticket" },
    });
    expect(page.text()).toContain(i18n.global.t("forbidden"));
    expect(page.text()).not.toContain(row.timer);
    expect(page.find("button").exists()).toBe(false);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
