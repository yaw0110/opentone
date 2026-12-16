import { beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import type { Song } from "../api";
import { CARD_PLAYLIST_NAME, showcaseOfPresented } from "./showcase";
import { presentOriginLabel } from "./present";
import { runCardAction, type CardActionDeps } from "./cardActions";
import { usePresentStore } from "../stores/present";
import { externalOrigin } from "./queueOrigin";

const song = (id: string, name = `歌${id}`): Song => ({ id, name, artist: "甲", source: "qq" });
const origin = externalOrigin("mcp");

describe("presented song card (B1)", () => {
  beforeEach(() => setActivePinia(createPinia()));

  it("reads title, note, whole songs and validated buttons from present_songs' payload", () => {
    const c = showcaseOfPresented({
      title: "  通勤推荐 ",
      note: "按你的口味挑的",
      songs: [song("1"), { bad: true }, song("2")],
      actions: [
        { kind: "download" },
        { kind: "save_playlist", name: "通勤" },
        { kind: "delete_everything" },
        { kind: "add_to_playlist", playlistId: "pl_1", playlistName: "跑步" },
      ],
    });
    expect(c).toEqual({
      state: "ok",
      title: "通勤推荐",
      note: "按你的口味挑的",
      songs: [song("1"), song("2")],
      actions: [{ kind: "download" }, { kind: "save_playlist", name: "通勤" }, { kind: "add_to_playlist", playlistId: "pl_1", playlistName: "跑步" }],
    });
    // no title falls back like show_songs does; a card with no songs is still a card (empty state)
    expect(showcaseOfPresented({ songs: [] })).toEqual({ state: "ok", title: "推荐歌曲", note: "", songs: [], actions: [] });
  });

  it("carries the server's merged row: builtins, the fixed playlist name and no extra 播放全部", () => {
    const c = showcaseOfPresented({
      title: "写代码 BGM",
      songs: [song("1")],
      actions: [{ kind: "save_playlist", name: "写代码 BGM" }],
      builtins: [{ kind: "add_to_playlist" }],
      actions_handle: "present_songs",
      play_button: false,
    });
    expect(c.builtins).toEqual([{ kind: "add_to_playlist" }]);
    expect(c.actionsHandle).toBe("present_songs");
    expect(c.playButton).toBe(false);
    // The window's own 存为歌单 then names a fixed playlist, never the model's title.
    expect(CARD_PLAYLIST_NAME).toBe("推荐歌曲");
    // An older payload has no builtins / play_button: the card keeps its own three.
    const old = showcaseOfPresented({ songs: [song("1")], actions: [{ kind: "play" }] });
    expect(old.builtins).toBeUndefined();
    expect(old.playButton).toBeUndefined();
  });

  it("names who put the card on the screen", () => {
    expect(presentOriginLabel("mcp", "mcp:WorkBuddy")).toBe("外部 agent · WorkBuddy");
    expect(presentOriginLabel("mcp", "mcp:Work%20Buddy")).toBe("外部 agent · Work Buddy");
    expect(presentOriginLabel("cli", "cli")).toBe("命令行");
    expect(presentOriginLabel("mcp", "mcp")).toBe("外部 agent");
    expect(presentOriginLabel(undefined, undefined)).toBe("外部 agent");
  });

  it("shows a card, replaces it with a newer one, and closes it", () => {
    const p = usePresentStore();
    const r = p.show({ songs: [song("1")], title: "夜跑" }, "mcp", "mcp:WorkBuddy");
    expect(r).toEqual({ presented: true, shown: 1 });
    expect(p.card).toMatchObject({ card: { title: "夜跑", songs: [song("1")] }, source: "mcp", by: "mcp:WorkBuddy" });
    p.show({ songs: [song("2")] }, "cli", "cli");
    expect(p.card?.card.songs).toEqual([song("2")]);
    p.close();
    expect(p.card).toBeNull();
  });

  it("存为歌单 on a presented card writes for the outside caller, and >10 首下载 still asks", async () => {
    const lists: { id: string; name: string; songs: Song[] }[] = [];
    const seen: { by?: unknown }[] = [];
    const lib = {
      loaded: true,
      init: vi.fn(async () => {}),
      playlists: lists,
      find: (id: string) => lists.find((x) => x.id === id),
      create: (name: string) => {
        const p = { id: `pl_${lists.length + 1}`, name, songs: [] as Song[] };
        lists.push(p);
        return p;
      },
      addSong: (id: string, s: Song) => {
        const p = lists.find((x) => x.id === id)!;
        if (p.songs.some((x) => x.id === s.id)) return false;
        p.songs.push(s);
        return true;
      },
      as: <T,>(by: unknown, fn: () => T): T => {
        seen.push({ by });
        return fn();
      },
    };
    const confirm = vi.fn(async () => false);
    const deps: CardActionDeps = {
      lib,
      player: { setQueue: vi.fn(), appendToQueue: vi.fn(async () => {}) },
      downloads: { enqueue: vi.fn(async () => {}) },
      confirm,
      say: vi.fn(),
      by: { actor: "mcp:WorkBuddy" },
    };
    const res = await runCardAction({ kind: "save_playlist", name: "通勤" }, [song("1"), song("2")], origin, deps);
    expect(res?.data).toMatchObject({ action: "save_playlist", name: "通勤", added: 2 });
    expect(seen).toEqual([{ by: { actor: "mcp:WorkBuddy" } }]);
    // play/queue still go through the stores, filed under the outside caller's queue group
    await runCardAction({ kind: "play" }, [song("1")], origin, deps);
    expect(deps.player.setQueue).toHaveBeenCalledWith([song("1")], 0, true, origin);
    // download over 10 asks the same confirm bar as show_songs, and a refusal stops it
    const many = Array.from({ length: 11 }, (_, i) => song(String(i)));
    expect(await runCardAction({ kind: "download" }, many, origin, deps)).toBeNull();
    expect(confirm).toHaveBeenCalledWith("下载这 11 首歌？");
    expect(deps.downloads.enqueue).not.toHaveBeenCalled();
    // a user's own card (no by) has no actor: the previous show_songs behaviour is unchanged
    const own: CardActionDeps = { ...deps, by: undefined };
    await runCardAction({ kind: "save_playlist", name: "我的" }, [song("9")], undefined, own);
    expect(seen).toHaveLength(1);
  });
});
