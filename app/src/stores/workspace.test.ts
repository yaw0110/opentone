import { createPinia, setActivePinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  getState: vi.fn(async () => null),
  putState: vi.fn(async () => {}),
}));

import { useUiStore } from "./ui";
import { useWorkspaceStore } from "./workspace";

describe("workspace echo", () => {
  beforeEach(() => {
    setActivePinia(createPinia());
    vi.useFakeTimers();
    vi.setSystemTime(1_000_000);
  });
  afterEach(() => vi.useRealTimers());

  it("does nothing in App mode, so the caller keeps its toast", () => {
    const ws = useWorkspaceStore();
    expect(ws.echo({ tool: "create_playlist", target: { playlistId: "u1" }, text: "新建了歌单" })).toBe(false);
    expect(ws.tab).toBe("now");
    expect(ws.banner).toBeNull();
  });

  it("switches to the playlist, flashes the new rows and offers undo", () => {
    useUiStore().setMode("agent");
    const ws = useWorkspaceStore();
    const undo = vi.fn();
    const seen = ws.echo({ tool: "add_to_playlist", source: "app", text: "向『跑步』添加了 2 首", target: { playlistId: "u1" }, added: ["kw:1", "kw:2"], undo });
    expect(seen).toBe(true);
    expect(ws.tab).toBe("playlists");
    expect(ws.playlistId).toBe("u1");
    expect(ws.flash).toMatchObject({ playlistId: "u1", added: ["kw:1", "kw:2"] });
    expect(ws.banner?.text).toBe("助手刚刚：向『跑步』添加了 2 首");
    expect(ws.banner?.undo).toBe(undo);
    vi.advanceTimersByTime(3000);
    expect(ws.flash).toBeNull();
  });

  it("only marks the tab while the user is using the panel", () => {
    useUiStore().setMode("agent");
    const ws = useWorkspaceStore();
    ws.setTab("toplists");
    ws.touch();
    vi.advanceTimersByTime(2000);
    ws.echo({ tool: "play", source: "mcp", text: "播放『晴天』", queueKeys: ["kw:1"] });
    expect(ws.tab).toBe("toplists");
    expect(ws.dots.now).toBe(true);
    expect(ws.banner?.text).toBe("外部 agent 刚刚：播放『晴天』");
    // after 5 quiet seconds the next change may take the focus again
    vi.advanceTimersByTime(5000);
    ws.echo({ tool: "playback_control", source: "app", text: "暂停了播放" });
    expect(ws.tab).toBe("now");
    expect(ws.dots.now).toBe(false);
  });

  it("leaves pure lookups alone", () => {
    useUiStore().setMode("agent");
    const ws = useWorkspaceStore();
    expect(ws.echo({ tool: "search_songs" })).toBe(false);
    expect(ws.tab).toBe("now");
  });

  it("marks the toggle when the panel is hidden, and the caller still toasts", () => {
    useUiStore().setMode("agent");
    const ws = useWorkspaceStore();
    ws.hide();
    expect(ws.echo({ tool: "create_playlist", target: { playlistId: "u2" }, text: "x" })).toBe(false);
    expect(ws.unseen).toBe(true);
    expect(ws.tab).toBe("playlists");
  });

  it("opens a chart for get_toplist_songs and reveals on request", () => {
    useUiStore().setMode("agent");
    const ws = useWorkspaceStore();
    ws.hide();
    ws.reveal("get_toplist_songs", { platform: "netease", id: "3778678" }, {});
    expect(ws.visible).toBe(true);
    expect(ws.tab).toBe("toplists");
    expect(ws.toplist).toMatchObject({ platform: "netease", id: "3778678" });
  });

  it("keeps the width within bounds", () => {
    const ws = useWorkspaceStore();
    ws.setWidth(50);
    expect(ws.width).toBe(300);
    ws.setWidth(5000);
    expect(ws.width).toBe(640);
  });

  it("opens a platform playlist from a conversation card over the current tab, until a tab is picked", () => {
    useUiStore().setMode("agent");
    const ws = useWorkspaceStore();
    ws.hide();
    ws.openCollection({ kind: "playlist", platform: "netease", id: "p1", name: "写代码" });
    expect(ws.visible).toBe(true);
    expect(ws.collection).toMatchObject({ kind: "playlist", id: "p1", name: "写代码" });
    const first = ws.collection!.seq;
    ws.openCollection({ kind: "album", platform: "qq", id: "a1", name: "叶惠美" });
    expect(ws.collection!.seq).toBeGreaterThan(first);
    ws.setTab("downloads");
    expect(ws.collection).toBeNull();
    ws.openCollection({ kind: "album", platform: "qq", id: "a1", name: "叶惠美" });
    ws.closeCollection();
    expect(ws.collection).toBeNull();
    expect(ws.tab).toBe("downloads");
  });

  it("opens a chart row on the 榜单 tab and one of my playlists on the 歌单 tab", () => {
    useUiStore().setMode("agent");
    const ws = useWorkspaceStore();
    ws.openCollection({ kind: "playlist", platform: "netease", id: "p1", name: "x" });
    ws.openToplist("netease", "3778678");
    expect(ws.collection).toBeNull();
    expect(ws.tab).toBe("toplists");
    expect(ws.toplist).toMatchObject({ platform: "netease", id: "3778678" });
    ws.openMine("u1");
    expect(ws.tab).toBe("playlists");
    expect(ws.playlistId).toBe("u1");
  });
});
