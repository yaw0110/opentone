import { describe, expect, it, vi } from "vitest";
import type { Song } from "../api";
import { actionKey, actionLabel, runCardAction, type CardActionDeps } from "./cardActions";
import type { SuggestedAction } from "./showcase";

const song = (id: string): Song => ({ id, name: `歌${id}`, artist: "甲", source: "qq" });
const origin = { key: "session:s1", kind: "session" as const, title: "夜跑" };

function deps(over: Partial<CardActionDeps> = {}) {
  const lists: { id: string; name: string; songs: Song[] }[] = [{ id: "pl_1", name: "通勤", songs: [song("1")] }];
  const lib = {
    loaded: true,
    init: vi.fn(async () => {}),
    playlists: lists,
    find: (id: string) => lists.find((p) => p.id === id),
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
  };
  const d = {
    lib,
    player: { setQueue: vi.fn(), appendToQueue: vi.fn(async () => {}) },
    downloads: { enqueue: vi.fn(async () => {}) },
    confirm: vi.fn(async () => true),
    say: vi.fn(),
    ...over,
  } satisfies CardActionDeps;
  return { d, lists };
}

const four = [song("1"), song("2"), song("3"), song("4")];

describe("card actions (H1d)", () => {
  it("labels the buttons the way the card draws them", () => {
    expect(actionLabel({ kind: "save_playlist", name: "夜跑" })).toBe("存为歌单《夜跑》");
    expect(actionLabel({ kind: "add_to_playlist", playlistId: "pl_1", playlistName: "通勤" })).toBe("加入《通勤》");
    expect(actionLabel({ kind: "play" })).toBe("播放这些歌");
    expect(actionLabel({ kind: "queue" })).toBe("加入播放队列");
    expect(actionLabel({ kind: "download" })).toBe("下载这些歌");
    // one button per kind and target
    expect(actionKey({ kind: "play" })).not.toBe(actionKey({ kind: "queue" }));
    expect(actionKey({ kind: "save_playlist", name: "a" })).not.toBe(actionKey({ kind: "save_playlist", name: "b" }));
  });

  it("存为歌单 makes a new playlist and says which one and how many", async () => {
    const { d, lists } = deps();
    const res = await runCardAction({ kind: "save_playlist", name: "夜跑" }, four, origin, d);
    expect(res).toEqual({
      text: "用户在歌曲卡片上：存为歌单《夜跑》（4 首）",
      data: { action: "save_playlist", playlistId: "pl_2", name: "夜跑", added: 4, count: 4 },
    });
    expect(lists[1]!.songs).toHaveLength(4);
  });

  it("加入歌单 adds to the one named and counts what was already there", async () => {
    const { d, lists } = deps();
    const a: SuggestedAction = { kind: "add_to_playlist", playlistId: "pl_1", playlistName: "通勤" };
    const res = await runCardAction(a, four, origin, d);
    expect(res?.text).toBe("用户在歌曲卡片上：加入歌单《通勤》（新增 3 首，1 首本来就在）");
    expect(res?.data).toMatchObject({ action: "add_to_playlist", playlistId: "pl_1", name: "通勤", added: 3 });
    expect(lists[0]!.songs).toHaveLength(4);
  });

  it("加入歌单 does nothing for a playlist that is gone", async () => {
    const { d, lists } = deps();
    const res = await runCardAction({ kind: "add_to_playlist", playlistId: "pl_9", playlistName: "没了" }, four, origin, d);
    expect(res).toBeNull();
    expect(d.say).toHaveBeenCalledWith("这个歌单已经不存在了", "error");
    expect(lists).toHaveLength(1);
  });

  it("播放 replaces the queue and 加入队列 appends, both filed under the conversation", async () => {
    const { d } = deps();
    expect((await runCardAction({ kind: "play" }, four, origin, d))?.text).toBe("用户在歌曲卡片上：播放全部（4 首）");
    expect(d.player.setQueue).toHaveBeenCalledWith(four, 0, true, origin);
    expect((await runCardAction({ kind: "queue" }, four, origin, d))?.text).toBe("用户在歌曲卡片上：加入播放队列（4 首）");
    expect(d.player.appendToQueue).toHaveBeenCalledWith(four, origin);
  });

  it("下载 asks first only above 10, and only with the right to download", async () => {
    const { d } = deps();
    expect((await runCardAction({ kind: "download" }, four, origin, d))?.data).toMatchObject({ action: "download", count: 4 });
    expect(d.confirm).not.toHaveBeenCalled();
    expect(d.downloads.enqueue).toHaveBeenCalledTimes(4);

    const many = Array.from({ length: 11 }, (_, i) => song(String(i)));
    const no = deps({ confirm: vi.fn(async () => false) });
    expect(await runCardAction({ kind: "download" }, many, origin, no.d)).toBeNull();
    expect(no.d.confirm).toHaveBeenCalledWith("下载这 11 首歌？");
    expect(no.d.downloads.enqueue).not.toHaveBeenCalled();
    const yes = deps();
    expect(await runCardAction({ kind: "download" }, many, origin, yes.d)).not.toBeNull();
    expect(yes.d.downloads.enqueue).toHaveBeenCalledTimes(11);
  });

  it("an empty card does nothing", async () => {
    const { d } = deps();
    expect(await runCardAction({ kind: "play" }, [], origin, d)).toBeNull();
  });
});
