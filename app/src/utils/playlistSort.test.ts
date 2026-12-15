import { describe, expect, it } from "vitest";
import type { Song } from "../api";
import { normalizePlaylistSort, pickFocusKey, sortPlaylistSongs } from "./playlistSort";

const s = (id: string, extra: Partial<Song> = {}): Song => ({
  id,
  name: `n${id}`,
  artist: `a${id}`,
  source: "netease",
  ...extra,
});

describe("playlistSort", () => {
  it("normalizes unknown sort to default", () => {
    expect(normalizePlaylistSort("")).toBe("default");
    expect(normalizePlaylistSort("nope")).toBe("default");
    expect(normalizePlaylistSort("name")).toBe("name");
  });

  it("keeps storage order in default mode", () => {
    const list = [s("1"), s("2"), s("3")];
    expect(sortPlaylistSongs(list, "default")).toEqual(list);
  });

  it("sorts added: newer first, missing addedAt after, stable among ties", () => {
    const list = [
      s("1", { addedAt: 100 }),
      s("2", { addedAt: 300 }),
      s("3"),
      s("4", { addedAt: 200 }),
      s("5"),
    ];
    expect(sortPlaylistSongs(list, "added").map((x) => x.id)).toEqual(["2", "4", "1", "3", "5"]);
  });

  it("sorts name and artist with zh locale, blanks last, stable ties", () => {
    const byName = [s("1", { name: "波波" }), s("2", { name: "阿宝" }), s("3", { name: "" }), s("4", { name: "阿宝" })];
    expect(sortPlaylistSongs(byName, "name").map((x) => x.id)).toEqual(["2", "4", "1", "3"]);
    const byArtist = [s("1", { artist: "" }), s("2", { artist: "李四" }), s("3", { artist: "张三" })];
    expect(sortPlaylistSongs(byArtist, "artist").map((x) => x.id)).toEqual(["2", "3", "1"]); // 拼音 li < zhang
  });

  it("sorts duration short to long, missing last", () => {
    const list = [s("1", { duration: 200 }), s("2", { duration: 100 }), s("3"), s("4", { duration: 150 })];
    expect(sortPlaylistSongs(list, "duration").map((x) => x.id)).toEqual(["2", "4", "1", "3"]);
  });

  it("pickFocusKey follows display order when sort is not default", () => {
    const songs = [s("1", { name: "乙", addedAt: 1 }), s("2", { name: "甲", addedAt: 2 }), s("3", { name: "丙", addedAt: 3 })];
    expect(pickFocusKey(songs, "default", ["netease:1", "netease:3"])).toBe("netease:1");
    expect(pickFocusKey(songs, "name", ["netease:1", "netease:3"])).toBe("netease:3"); // 丙 bing 在 乙 yi 前
    expect(pickFocusKey(songs, "added", ["netease:1", "netease:3"])).toBe("netease:3");
  });
});