import { describe, expect, it } from "vitest";
import { BUSY_MS, OP_TOOL, bannerText, decideEcho, echoTab, echoTarget, isBusy, revealTab } from "./echo";

describe("workspace echo rules", () => {
  it("sends every change to the tab where it shows; lookups do not move the workspace", () => {
    const table: Record<string, string | null> = {
      create_playlist: "playlists",
      add_to_playlist: "playlists",
      remove_from_playlist: "playlists",
      reorder_playlist: "playlists",
      rename_playlist: "playlists",
      delete_playlist: "playlists",
      play: "now",
      playback_control: "now",
      download_songs: "downloads",
      retry_download: "downloads",
      get_toplist_songs: "toplists",
      list_toplists: "toplists",
      search_songs: null,
      get_lyrics: null,
      get_my_playlist: null,
      list_downloads: null,
    };
    for (const [tool, tab] of Object.entries(table)) expect(echoTab(tool), tool).toBe(tab);
  });

  it("still lets a lookup step open its content on request", () => {
    expect(revealTab("get_my_playlist")).toBe("playlists");
    expect(revealTab("get_now_playing")).toBe("now");
    expect(revealTab("list_downloads")).toBe("downloads");
    expect(revealTab("search_songs")).toBeNull();
  });

  it("maps every window command to its tool", () => {
    for (const tool of Object.values(OP_TOOL)) expect(echoTab(tool)).not.toBeNull();
  });

  it("does not take the panel from a user who touched it in the last 5 seconds", () => {
    const now = 100_000;
    expect(isBusy(now, 0)).toBe(false);
    expect(decideEcho("add_to_playlist", now, 0)).toEqual({ switchTo: "playlists" });
    expect(decideEcho("add_to_playlist", now, now - 1000)).toEqual({ dot: "playlists" });
    expect(decideEcho("add_to_playlist", now, now - BUSY_MS)).toEqual({ switchTo: "playlists" });
    expect(decideEcho("search_songs", now, 0)).toBeNull();
  });

  it("finds what to open in the tab", () => {
    expect(echoTarget("create_playlist", { name: "x" }, { id: "u9", name: "x" })).toEqual({ playlistId: "u9" });
    expect(echoTarget("add_to_playlist", { playlist_id: "u1" }, { added: 2 })).toEqual({ playlistId: "u1" });
    expect(echoTarget("delete_playlist", { playlist_id: "u1" }, {})).toEqual({});
    expect(echoTarget("get_toplist_songs", { id: "19723756", platform: "netease" }, {})).toEqual({ toplist: { platform: "netease", id: "19723756" } });
    expect(echoTarget("list_toplists", {}, { platform: "qq" })).toEqual({ toplist: { platform: "qq" } });
    expect(echoTarget("play", {}, {})).toEqual({});
  });

  it("says who did it", () => {
    expect(bannerText("app", "添加了 3 首")).toBe("助手刚刚：添加了 3 首");
    expect(bannerText("mcp", "添加了 3 首")).toBe("外部 agent 刚刚：添加了 3 首");
    expect(bannerText(undefined, "暂停了播放")).toBe("外部 agent 刚刚：暂停了播放");
  });
});
