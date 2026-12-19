import { beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import type { FeedInspect, FeedStatus } from "../api";
import { feedSubscribeRequest } from "../ui/feedSubscribe";

/* The subscription store: inspect → confirm → list refreshed; errors read back; cancel removes everything. */
const srv = vi.hoisted(() => ({
  feeds: [] as unknown[],
  calls: [] as string[],
  inspected: [] as unknown[],
  inspectError: null as Error | null,
  addError: null as Error | null,
  inspectResult: null as unknown,
  addResult: null as unknown,
  pluginsRefreshed: 0,
}));

vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  listFeeds: async () => ({ feeds: srv.feeds }),
  inspectFeed: async (input: unknown) => {
    srv.inspected.push(input);
    if (srv.inspectError) throw srv.inspectError;
    return srv.inspectResult;
  },
  addFeed: async (stageId: string) => {
    srv.calls.push(`add ${stageId}`);
    if (srv.addError) throw srv.addError;
    return srv.addResult;
  },
  refreshFeed: async (id: string) => void srv.calls.push(`refresh ${id}`),
  removeFeed: async (id: string) => void srv.calls.push(`remove ${id}`),
  pluginFailure: (err: unknown) => `原因：${(err as Error).message}`,
}));
vi.mock("./plugins", () => ({ usePluginsStore: () => ({ refresh: async () => void srv.pluginsRefreshed++ }) }));

import { useFeedsStore } from "./feeds";

const status = (over: Partial<FeedStatus> = {}): FeedStatus => ({
  id: "f1",
  host: "feeds.example",
  state: "ok",
  attention: false,
  plugins: [{ id: "a", name: "甲", version: "1.0.0", hosts: [], status: "loaded" }, { id: "b", name: "乙", hosts: [], status: "needs_approval" }],
  ...over,
});
const inspected = (over: Partial<FeedInspect> = {}): FeedInspect => ({
  stageId: "stage-1",
  id: "f1",
  host: "feeds.example",
  existing: false,
  plugins: [],
  skipped: [],
  expiresAt: 0,
  ...over,
});

/** Waits for the confirmation to open, then answers it as the dialog would. */
async function answer(ok: boolean) {
  for (let i = 0; i < 20 && !feedSubscribeRequest.value; i++) await new Promise((r) => setTimeout(r, 0));
  expect(feedSubscribeRequest.value).not.toBeNull();
  const shown = feedSubscribeRequest.value!.inspect;
  feedSubscribeRequest.value!.choose(ok);
  return shown;
}

beforeEach(() => {
  setActivePinia(createPinia());
  Object.assign(srv, { feeds: [], calls: [], inspected: [], inspectError: null, addError: null, inspectResult: inspected(), addResult: status(), pluginsRefreshed: 0 });
  feedSubscribeRequest.value = null;
});

describe("feeds store", () => {
  it("loads the list", async () => {
    srv.feeds = [status()];
    const s = useFeedsStore();
    await s.load();
    expect(s.loaded).toBe(true);
    expect(s.list.map((f) => f.host)).toEqual(["feeds.example"]);
  });

  it("subscribing inspects the address, asks, adds the staged check, and refreshes both lists", async () => {
    const s = useFeedsStore();
    srv.feeds = [status()];
    const p = s.subscribe({ url: "https://feeds.example/secret/plugins.json" });
    const shown = await answer(true);
    expect(shown.host).toBe("feeds.example");
    const r = await p;
    expect(srv.inspected).toEqual([{ url: "https://feeds.example/secret/plugins.json" }]);
    expect(srv.calls).toEqual(["add stage-1"]);
    expect(r).toMatchObject({ kind: "ok", loaded: 1 });
    expect(s.list).toHaveLength(1);
    expect(srv.pluginsRefreshed).toBe(1);
    expect(s.busy).toBe(false);
  });

  it("declining adds nothing", async () => {
    const s = useFeedsStore();
    const p = s.subscribe({ url: "https://x.example/p.json" });
    await answer(false);
    expect(await p).toEqual({ kind: "cancelled" });
    expect(srv.calls).toEqual([]);
    expect(feedSubscribeRequest.value).toBeNull();
  });

  it("re-confirming asks the sidecar by id", async () => {
    const s = useFeedsStore();
    srv.inspectResult = inspected({ existing: true });
    const p = s.subscribe({ id: "f1" });
    const shown = await answer(true);
    expect(shown.existing).toBe(true);
    await p;
    expect(srv.inspected).toEqual([{ id: "f1" }]);
  });

  it("an inspect that fails gives the readable reason and shows no confirmation", async () => {
    const s = useFeedsStore();
    srv.inspectError = new Error("地址不能访问");
    expect(await s.subscribe({ url: "https://x.example/p.json" })).toEqual({ kind: "error", message: "原因：地址不能访问" });
    expect(feedSubscribeRequest.value).toBeNull();
    expect(s.busy).toBe(false);
  });

  it("an add that fails (expired check) reads back too", async () => {
    const s = useFeedsStore();
    srv.addError = new Error("已过期");
    const p = s.subscribe({ url: "https://x.example/p.json" });
    await answer(true);
    expect(await p).toEqual({ kind: "error", message: "原因：已过期" });
  });

  it("refresh starts a fetch and reloads the list; remove reloads feeds and plugins", async () => {
    const s = useFeedsStore();
    srv.feeds = [status({ state: "loading" })];
    expect(await s.refresh("f1")).toBe("");
    expect(s.list[0].state).toBe("loading");
    srv.feeds = [];
    expect(await s.remove("f1")).toBe("");
    expect(srv.calls).toEqual(["refresh f1", "remove f1"]);
    expect(s.list).toEqual([]);
    expect(srv.pluginsRefreshed).toBe(1);
  });
});
