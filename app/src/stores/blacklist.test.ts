import { beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import type { Song } from "../api";

type Blocked = { id: string; source: string; name: string; artist: string };
const remote: { keywords: string[]; songs: Blocked[] } = { keywords: [], songs: [] };
const calls = { keywords: [] as string[], songs: [] as Blocked[] };
const snap = () => JSON.parse(JSON.stringify(remote));

vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  getBlacklist: async () => snap(),
  addBlacklistKeyword: async (keyword: string) => {
    calls.keywords.push(keyword);
    if (!remote.keywords.includes(keyword)) remote.keywords.push(keyword);
    return snap();
  },
  removeBlacklistKeyword: async (keyword: string) => {
    remote.keywords = remote.keywords.filter((k) => k !== keyword);
    return snap();
  },
  addBlacklistSong: async (song: Blocked) => {
    calls.songs.push(song);
    if (!remote.songs.some((s) => s.id === song.id && s.source === song.source)) remote.songs.push({ ...song });
    return snap();
  },
  removeBlacklistSong: async (key: string) => {
    remote.songs = remote.songs.filter((s) => `${s.source}:${s.id}` !== key);
    return snap();
  },
}));
const { useBlacklistStore } = await import("./blacklist");
const song = (id: string, source = "kuwo"): Song => ({ id, source, name: `歌${id}`, artist: "a", cover: "x" });

describe("blacklist", () => {
  beforeEach(() => {
    remote.keywords = [];
    remote.songs = [];
    calls.keywords = [];
    calls.songs = [];
    setActivePinia(createPinia());
  });

  it("saves keywords normalised and without duplicates", async () => {
    const b = useBlacklistStore();
    await b.init();
    expect(await b.addKeyword("  DJ ")).toBe(true);
    expect(await b.addKeyword("dj")).toBe(false);
    expect(await b.addKeyword("   ")).toBe(false);
    await b.addKeyword("翻唱");
    await b.removeKeyword("dj");
    expect(calls.keywords).toEqual(["dj", "翻唱"]);
    expect(b.keywords).toEqual(["翻唱"]);
    expect(remote).toEqual({ keywords: ["翻唱"], songs: [] });
  });

  it("stores only what identifies and labels a song, and loads it back", async () => {
    const b = useBlacklistStore();
    await b.init();
    await b.addSong(song("1"), true);
    await b.addSong(song("1"), true);
    expect(calls.songs).toEqual([{ id: "1", source: "kuwo", name: "歌1", artist: "a" }]);
    expect(remote.songs).toEqual([{ id: "1", source: "kuwo", name: "歌1", artist: "a" }]);
    expect(b.has(song("1"))).toBe(true);
    expect(b.has(song("1", "qq"))).toBe(false);

    setActivePinia(createPinia());
    const again = useBlacklistStore();
    await again.init();
    expect(again.has(song("1"))).toBe(true);
    await again.removeSong({ id: "1", source: "kuwo" });
    expect(remote).toEqual({ keywords: [], songs: [] });
    expect(again.has(song("1"))).toBe(false);
  });
});
