import { describe, expect, it, vi } from "vitest";
import type { Song } from "../api";
import { messagesToItems, type ToolItem } from "./agentStream";
import { uniquePlaylistName } from "../stores/library";
import { playAll, saveAsPlaylist, showcaseOf, type LibraryLike } from "./showcase";
import { buildBlocks } from "./toolSteps";

const song = (id: string, name = `歌${id}`): Song => ({ id, name, artist: "甲", source: "qq" });
const step = (over: Partial<ToolItem>): ToolItem => ({ kind: "tool", key: "c1", name: "show_songs", arguments: { song_refs: ["s_1"], title: "写代码" }, phase: "done", ...over });

describe("song-list card", () => {
  it("reads title, note and whole songs from the stored result", () => {
    const c = showcaseOf(step({ ok: true, result: { title: "适合写代码", note: "安静", songs: [song("1"), { bad: true }, song("2")] } }));
    expect(c).toEqual({ state: "ok", title: "适合写代码", note: "安静", songs: [song("1"), song("2")], actions: [] });
    expect(showcaseOf(step({ phase: "running" }))).toMatchObject({ state: "loading", title: "写代码" });
    expect(showcaseOf(step({ ok: false, error: { code: "ref_expired", message: "song_ref 已失效，请重新搜索" } }))).toMatchObject({ state: "error", error: "song_ref 已失效，请重新搜索" });
    expect(showcaseOf(step({ arguments: {}, ok: true, result: { songs: [] } })).title).toBe("推荐歌曲");
  });

  it("reads the suggested actions the sidecar checked, and drops what it cannot draw", () => {
    const c = showcaseOf(
      step({
        ok: true,
        result: {
          songs: [song("1")],
          actions: [
            { kind: "save_playlist", name: "夜跑" },
            { kind: "add_to_playlist", playlistId: "pl_1", playlistName: "通勤" },
            { kind: "play" },
            { kind: "queue" },
            { kind: "download" },
            { kind: "delete_everything" },
            { kind: "save_playlist" },
            { kind: "add_to_playlist", playlistName: "没有 id" },
            "play",
          ],
        },
      }),
    );
    expect(c.actions).toEqual([
      { kind: "save_playlist", name: "夜跑" },
      { kind: "add_to_playlist", playlistId: "pl_1", playlistName: "通勤" },
      { kind: "play" },
      { kind: "queue" },
      { kind: "download" },
    ]);
    // a card that is not there yet, or failed, offers none
    expect(showcaseOf(step({ phase: "running" })).actions).toEqual([]);
    expect(showcaseOf(step({ ok: false, error: { code: "x", message: "y" } })).actions).toEqual([]);
  });

  it("is still there when the conversation is reopened", () => {
    const items = messagesToItems([
      { seq: 1, role: "user", text: "推荐几首写代码听的" },
      { seq: 2, role: "assistant", toolCalls: [{ id: "c1", name: "show_songs", arguments: { song_refs: ["s_1"], title: "写代码" } }] },
      { seq: 3, role: "tool", id: "c1", name: "show_songs", ok: true, result: { title: "写代码", songs: [song("1")] } },
      { seq: 4, role: "assistant", text: "挑了安静的。", usage: { total_tokens: 9 } },
    ]);
    const blocks = buildBlocks(items, false);
    expect(blocks.map((b) => b.kind)).toEqual(["user", "songs", "assistant", "footer"]);
    const card = blocks[1]!;
    if (card.kind !== "songs") throw new Error("no card");
    expect(showcaseOf(card.step).songs).toEqual([song("1")]);
    // a card is not a step
    expect(blocks[3]).toMatchObject({ kind: "footer", steps: 0 });
  });

  it("播放全部 replaces the queue from the first song, filed under the conversation", () => {
    const player = { setQueue: vi.fn() };
    const songs = [song("1"), song("2")];
    expect(playAll(player, songs)).toBe(true);
    expect(player.setQueue).toHaveBeenCalledWith(songs, 0);
    const origin = { key: "session:s1", kind: "session" as const, title: "夜跑" };
    expect(playAll(player, songs, origin)).toBe(true);
    expect(player.setQueue).toHaveBeenLastCalledWith(songs, 0, true, origin);
    expect(playAll(player, [])).toBe(false);
  });

  it("存为歌单 uses the library like the add-to-playlist menu, named after the title", () => {
    const lists: { id: string; name: string; songs: Song[] }[] = [{ id: "u0", name: "写代码", songs: [] }];
    const lib: LibraryLike = {
      playlists: lists,
      create: (name) => {
        const n = uniquePlaylistName(name, lists.map((x) => x.name));
        const p = { id: `u${lists.length}`, name: n, songs: [] as Song[] };
        lists.push(p);
        return p;
      },
      addSong: (id, s, opts) => {
        expect(opts?.quiet).toBe(true);
        const p = lists.find((x) => x.id === id)!;
        if (p.songs.some((x) => x.id === s.id)) return false;
        p.songs.push(s);
        return true;
      },
    };
    const res = saveAsPlaylist(lib, "写代码", [song("1"), song("2"), song("1")]);
    expect(res).toEqual({ id: "u1", name: "写代码 2", added: 2 });
    expect(lists[1]!.songs.map((s) => s.id)).toEqual(["1", "2"]);
    expect(saveAsPlaylist(lib, "空", [])).toBeNull();
    expect(uniquePlaylistName("  ", [])).toBe("推荐歌曲");
    expect(uniquePlaylistName("a", ["a", "a 2"])).toBe("a 3");
  });
});
