import { beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import { buildOpenLink, buildSetupLink } from "../utils/openLink";

/* Links and the clipboard: both only lead to a confirmation the app already has. */
const srv = vi.hoisted(() => ({
  kv: {} as Record<string, unknown>,
  codes: {} as Record<string, unknown>,
  subscribed: [] as unknown[],
  imported: [] as unknown[],
  feeds: [] as { id: string }[],
  subscribeOutcome: { kind: "cancelled" } as unknown,
  importOutcome: { kind: "cancelled" } as unknown,
  hold: null as Promise<void> | null,
}));

vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  getState: async (k: string) => srv.kv[k],
  putState: async (k: string, v: unknown) => void (srv.kv[k] = v),
  openSetupCode: async (code: string) => {
    if (!srv.codes[code]) throw new Error("这段配置码不完整或已损坏");
    return srv.codes[code];
  },
  pluginFailure: (err: unknown) => (err as Error).message,
}));
vi.mock("./feeds", () => ({
  useFeedsStore: () => ({
    loaded: true,
    list: srv.feeds,
    load: async () => {},
    subscribe: async (input: unknown) => {
      srv.subscribed.push(input);
      if (srv.hold) await srv.hold;
      return srv.subscribeOutcome;
    },
  }),
}));
vi.mock("./setup", () => ({
  useSetupStore: () => ({
    inspectURL: async (url: string, source: string) => {
      srv.imported.push({ url, source });
      return srv.importOutcome;
    },
    inspectText: async (text: string, source: string) => {
      srv.imported.push({ text, source });
      return srv.importOutcome;
    },
  }),
}));

import { useOpenLinkStore } from "./openLink";
import { toasts } from "./toast";

const stored = new Map<string, string>();
vi.stubGlobal("localStorage", {
  getItem: (k: string) => stored.get(k) ?? null,
  setItem: (k: string, v: string) => void stored.set(k, v),
  clear: () => stored.clear(),
});

const FEED = "https://example.com/s/plugins.json";
const tick = () => new Promise((r) => setTimeout(r, 0));

beforeEach(() => {
  setActivePinia(createPinia());
  Object.assign(srv, { kv: {}, codes: {}, subscribed: [], imported: [], feeds: [], hold: null });
  srv.subscribeOutcome = { kind: "cancelled" };
  srv.importOutcome = { kind: "cancelled" };
  toasts.value = [];
  localStorage.clear();
});

describe("open", () => {
  it("holds a link that arrives before the app is up, then opens it", async () => {
    const s = useOpenLinkStore();
    s.open(buildOpenLink("subscribe", FEED));
    await tick();
    expect(srv.subscribed).toEqual([]);
    await s.start();
    await tick();
    expect(srv.subscribed).toEqual([{ url: FEED }]);
  });

  it("sends subscribe to the feeds store and import to the setup store", async () => {
    const s = useOpenLinkStore();
    await s.start();
    srv.subscribeOutcome = { kind: "ok", feed: {}, loaded: 3 };
    s.open(buildOpenLink("subscribe", FEED));
    s.open(buildOpenLink("import", "https://example.com/m.env"));
    await tick();
    await tick();
    expect(srv.subscribed).toEqual([{ url: FEED }]);
    expect(srv.imported).toEqual([{ url: "https://example.com/m.env", source: "link" }]);
    expect(toasts.value.map((t) => t.message)).toEqual(["已订阅，载入 3 个音源"]);
  });

  it("opens a setup code part by part; its text goes back to the sidecar as the code", async () => {
    const code = "OTC1_abcdefghijklmnopqrstuvwxyz";
    const s = useOpenLinkStore();
    await s.start();
    srv.codes[code] = { subscribe: FEED, hasText: true };
    s.open(code);
    await tick();
    await tick();
    expect(srv.subscribed).toEqual([{ url: FEED }]);
    expect(srv.imported).toEqual([{ text: code, source: "link" }]);
    s.open("OTC1_damaged");
    await tick();
    expect(toasts.value.map((t) => t.message)).toEqual(["这段配置码不完整或已损坏"]);
  });

  it("offers a code copied inside a message; a damaged one is said once", async () => {
    const code = "OTC1_abcdefghijklmnopqrstuvwxyz";
    const s = useOpenLinkStore();
    await s.start();
    srv.codes[code] = { hasText: true };
    await s.checkClipboard(`给你：${code}`);
    await s.checkClipboard("OTC1_damagedcopyofthecode0000");
    await s.checkClipboard("OTC1_damagedcopyofthecode0000");
    expect(toasts.value.map((t) => t.message)).toEqual(["剪贴板里有一个 OpenTone 配置（配置码）", "这段配置码不完整或已损坏"]);
    expect(srv.imported).toEqual([]);
  });

  it("opens one confirmation at a time", async () => {
    const s = useOpenLinkStore();
    await s.start();
    let release = () => {};
    srv.hold = new Promise<void>((r) => (release = r));
    s.open(buildOpenLink("subscribe", FEED));
    s.open(buildOpenLink("import", "https://example.com/m.env"));
    await tick();
    expect(srv.subscribed.length).toBe(1);
    expect(srv.imported).toEqual([]);
    release();
    await tick();
    await tick();
    expect(srv.imported.length).toBe(1);
  });

  it("says why, with the host and never the address", async () => {
    const s = useOpenLinkStore();
    await s.start();
    srv.subscribeOutcome = { kind: "error", message: "链接必须是 https 地址" };
    s.open(buildOpenLink("subscribe", "https://example.com/secret-token/plugins.json"));
    s.open("opentone://play?x=1");
    s.open("opentone://subscribe?url=nope");
    await tick();
    const said = toasts.value.map((t) => t.message);
    expect(said).toContain("没能订阅 example.com：链接必须是 https 地址");
    expect(said.join()).not.toContain("secret-token");
    expect(said.filter((m) => m.includes("链接")).length).toBe(3);
    expect(srv.subscribed.length).toBe(1);
  });
});

/** The offer on screen: its text and its one button. */
const offer = () => {
  const t = toasts.value.find((x) => x.message.startsWith("剪贴板里有"));
  const a = t?.actions?.[0];
  return t && a && "run" in a ? { text: t.message, label: a.label, sticky: t.sticky, take: a.run } : null;
};

describe("clipboard", () => {
  it("offers a link once, and fetches nothing until it is taken", async () => {
    const s = useOpenLinkStore();
    await s.start();
    await s.checkClipboard("https://example.com/secret-token/plugins.json");
    expect(offer()).toMatchObject({ text: "剪贴板里有一个 OpenTone 音源订阅链接（example.com）", label: "订阅", sticky: true });
    expect(srv.subscribed).toEqual([]);
    offer()!.take();
    await tick();
    expect(srv.subscribed).toEqual([{ url: "https://example.com/secret-token/plugins.json" }]);
    toasts.value = [];
    await s.checkClipboard("https://example.com/secret-token/plugins.json");
    expect(offer()).toBeNull();
  });

  it("does not offer again after a restart, and keeps only a hash", async () => {
    const s = useOpenLinkStore();
    await s.start();
    await s.checkClipboard(FEED);
    expect(offer()).not.toBeNull();
    toasts.value = [];
    setActivePinia(createPinia());
    const again = useOpenLinkStore();
    await again.start();
    await again.checkClipboard(FEED);
    expect(offer()).toBeNull();
    expect(stored.get("ot.clipboardSeen")).toMatch(/^\["[0-9a-f]{64}"\]$/);
  });

  it("stays quiet about other text, a subscription already here, and when switched off", async () => {
    const s = useOpenLinkStore();
    await s.checkClipboard(FEED); // not started
    await s.start();
    await s.checkClipboard("https://example.com/");
    const { feedIdOf } = await import("../utils/openLink");
    srv.feeds = [{ id: await feedIdOf(FEED) }];
    await s.checkClipboard(FEED);
    srv.feeds = [];
    s.setWatching(false);
    await s.checkClipboard("https://example.com/other/plugins.json");
    expect(offer()).toBeNull();
    expect(srv.kv.clipboard_links).toBe(false);
  });

  it("offers both parts of a setup link, and only the setup file when the subscription is here", async () => {
    const s = useOpenLinkStore();
    await s.start();
    await s.checkClipboard(buildSetupLink(FEED, "https://models.example.org/m.env"));
    expect(offer()).toMatchObject({ text: "剪贴板里有一个 OpenTone 音源订阅和配置链接（example.com、models.example.org）", label: "订阅" });
    offer()!.take();
    await tick();
    await tick();
    expect(srv.subscribed).toEqual([{ url: FEED }]);
    expect(srv.imported).toEqual([{ url: "https://models.example.org/m.env", source: "link" }]);

    toasts.value = [];
    const { feedIdOf } = await import("../utils/openLink");
    srv.feeds = [{ id: await feedIdOf(FEED) }];
    await s.checkClipboard(buildSetupLink(FEED, "https://example.com/other.env"));
    expect(offer()).toMatchObject({ text: "剪贴板里有一个 OpenTone 配置链接（example.com）", label: "导入" });
  });

  it("reads the switch from kv", async () => {
    srv.kv.clipboard_links = false;
    const s = useOpenLinkStore();
    await s.start();
    expect(s.watching).toBe(false);
  });
});
