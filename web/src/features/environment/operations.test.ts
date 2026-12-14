// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin, useQuery } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { defineComponent, ref } from "vue";
import { createRouter, createMemoryHistory } from "vue-router";
import { it, vi, expect } from "vitest";
import { i18n } from "../../i18n";
import { useEvents } from "./events";
import Operations from "./Operations.vue";

it("refreshes an offline completion and distinguishes denial from empty history", async () => {
  const streams: Stream[] = [];
  class Stream {
    onmessage!: (event: { data: string }) => void;
    close = vi.fn();
    constructor(public url: string) {
      streams.push(this);
    }
  }
  vi.stubGlobal("EventSource", Stream);
  const row = {
    id: "scan-id",
    status: "running",
    progress: 50,
    result: "pending",
    updatedAt: 12345,
  };
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockResolvedValueOnce(Response.json({ data: [row] }))
      .mockResolvedValueOnce(
        Response.json({
          data: [
            { ...row, status: "done", progress: 100, result: "published" },
          ],
        }),
      )
      .mockResolvedValueOnce(
        Response.json({ error: { code: "forbidden" } }, { status: 403 }),
      )
      .mockResolvedValueOnce(Response.json({ data: [] })),
  );
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/operations", component: Operations }],
  });
  await router.push("/operations");
  const page = mount(
    defineComponent({
      components: { Operations },
      setup() {
        useEvents(ref({ username: "owner", role: "admin" }));
      },
      template: "<Operations/>",
    }),
    { global: { plugins: [router, VueQueryPlugin, i18n] } },
  );
  try {
    expect(page.text()).toContain(i18n.global.t("fetching"));
    await flushPromises();
    expect(streams[0].url).toContain("topic=operations&topic=environment");
    expect(page.text()).toContain("50%");
    expect(page.text()).toContain(i18n.global.t("cancel"));
    streams[0].onmessage({ data: "operations" });
    await flushPromises();
    expect(page.text()).toContain("100%");
    expect(page.text()).toContain(i18n.global.t("published"));
    expect(page.findAll("button")).toHaveLength(1);
    await page.get("button").trigger("click");
    await flushPromises();
    expect(page.get("[role=alert]").text()).toContain(
      i18n.global.t("forbidden"),
    );
    await page.get("button").trigger("click");
    await flushPromises();
    expect(page.text()).toContain(i18n.global.t("empty"));
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
  expect(streams[0].close).toHaveBeenCalled();
});

it("rechecks identity before retrying and evicts the previous account's queries", async () => {
  vi.useFakeTimers();
  const streams: Stream[] = [];
  class Stream {
    onerror!: () => void;
    close = vi.fn();
    constructor(public url: string) {
      streams.push(this);
    }
  }
  vi.stubGlobal("EventSource", Stream);
  const client = new QueryClient();
  const previous = { username: "first", role: "admin" };
  const next = { username: "second", role: "admin" };
  client.setQueryData(["session"], previous);
  client.setQueryData(["settings"], { revision: "old" });
  client.setQueryData(["operations", ""], ["old"]);
  const fetch = vi
    .fn()
    .mockRejectedValueOnce(new Error())
    .mockResolvedValueOnce(Response.json({ data: previous }))
    .mockResolvedValueOnce(Response.json({ data: next }))
    .mockResolvedValueOnce(
      Response.json({ error: { code: "unauthorized" } }, { status: 401 }),
    );
  vi.stubGlobal("fetch", fetch);
  const page = mount(
    defineComponent({
      setup() {
        const { data } = useQuery<typeof previous | null>({
          queryKey: ["session"],
          enabled: false,
        });
        useEvents(data);
        return () => null;
      },
    }),
    { global: { plugins: [[VueQueryPlugin, { queryClient: client }]] } },
  );
  try {
    streams[0].onerror();
    expect(streams[0].close).toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(3000);
    expect(streams).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(3000);
    expect(client.getQueryState(["settings"])?.isInvalidated).toBe(true);
    streams[1].onerror();
    await vi.advanceTimersByTimeAsync(3000);
    expect(client.getQueryData(["session"])).toEqual(next);
    expect(client.getQueryData(["operations", ""])).toBeUndefined();
    expect(streams).toHaveLength(3);
    streams[2].onerror();
    await vi.advanceTimersByTimeAsync(6000);
    expect(client.getQueryData(["session"])).toBeNull();
    expect(streams).toHaveLength(3);
    expect(fetch.mock.calls.map((c) => c[0])).toEqual(
      Array(4).fill("/api/session?observe=true"),
    );
  } finally {
    page.unmount();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  }
});

it("shows partial directory results and signals cancellation", async () => {
  const row = {
    id: "job",
    status: "running",
    result: "permissions",
    progress: 50,
    updatedAt: 123,
    summary: {
      path: "/data",
      remaining: 2,
      success: 1,
      failed: 1,
      unknown: 0,
      skipped: 3,
      failures: ["/data/a"],
      reasons: { link: 3 },
    },
  };
  const fetch = vi.fn(async (path: string) => {
    if (path === "/api/csrf") return Response.json({ data: { csrf: "token" } });
    if (path.endsWith("/cancel")) {
      row.status = "cancelled";
      return Response.json({ data: { status: "ok" } });
    }
    return Response.json({ data: [row] });
  });
  vi.stubGlobal("fetch", fetch);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/operations", component: Operations }],
  });
  await router.push("/operations");
  const page = mount(Operations, {
    global: { plugins: [router, VueQueryPlugin, i18n] },
  });
  try {
    await flushPromises();
    expect(page.text()).toContain(i18n.global.t("dir_progress", row.summary));
    expect(page.get("details").text()).toContain("/data/a");
    await page.get("td button").trigger("click");
    await flushPromises();
    expect(page.text()).toContain(i18n.global.t("cancelled"));
    expect(page.find("td button").exists()).toBe(false);
  } finally {
    page.unmount();
    vi.unstubAllGlobals();
  }
});
