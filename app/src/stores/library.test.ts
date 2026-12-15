import { beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import { nextTick } from "vue";
import type { Song } from "../api";
import { DEFAULT_ID, useLibraryStore } from "./library";

const mem = new Map<string, string>();
vi.stubGlobal("localStorage", {
  getItem: (k: string) => mem.get(k) ?? null,
  setItem: (k: string, v: string) => void mem.set(k, v),
  removeItem: (k: string) => void mem.delete(k),
});

/** Stand-in for the sidecar's playlist operations (soft delete included). */
const server = vi.hoisted(() => ({ lib: undefined as undefined | ReturnType<typeof import("../test/fakeLibraryApi").createFakeLibrary> }));
vi.mock("../api", async (orig) => {
  const { createFakeLibrary } = await import("../test/fakeLibraryApi");
  server.lib = createFakeLibrary();
  return { ...(await orig<typeof import("../api")>()), ...server.lib.api };
});
const fake = () => server.lib!;

const song = (id: string, source = "netease"): Song => ({ id, name: `s${id}`, artist: "a", source });

async function fresh() {
  setActivePinia(createPinia());
  const lib = useLibraryStore();
  await lib.init();
  return lib;
}

describe("library store", () => {
  beforeEach(() => {
    mem.clear();
    fake().reset();
  });

  it("always has the default 我的歌单, which cannot be deleted", async () => {
    const lib = await fresh();
    expect(lib.playlists.map((p) => p.name)).toEqual(["我的歌单"]);
    lib.remove(DEFAULT_ID);
    expect(lib.playlists).toHaveLength(1);
  });

  it("adds without duplicates and strips merged-row fields", async () => {
    const lib = await fresh();
    const merged = { ...song("1"), sources: [song("1")], platforms: ["netease"] };
    expect(lib.addSong(DEFAULT_ID, merged)).toBe(true);
    expect(lib.addSong(DEFAULT_ID, song("1"))).toBe(false);
    expect(lib.addSong(DEFAULT_ID, song("1", "kugou"))).toBe(true);
    const songs = lib.find(DEFAULT_ID)!.songs;
    expect(songs).toHaveLength(2);
    expect(songs[0]).not.toHaveProperty("sources");
    lib.removeSong(DEFAULT_ID, song("1"));
    expect(lib.find(DEFAULT_ID)!.songs.map((s) => s.source)).toEqual(["kugou"]);
  });

  it("isSaved checks every playlist and any version of a merged row", async () => {
    const lib = await fresh();
    const p = lib.create("跑步")!;
    lib.addSong(p.id, song("2", "kugou"));
    expect(lib.isSaved(song("2", "kugou"))).toBe(true);
    expect(lib.isSaved(song("2"))).toBe(false);
    expect(lib.isSaved({ ...song("7"), sources: [song("7"), song("2", "kugou")] })).toBe(true);
    lib.removeSong(p.id, song("2", "kugou"));
    expect(lib.isSaved(song("2", "kugou"))).toBe(false);
  });

  it("adds numeric suffixes when create or rename would collide", async () => {
    const lib = await fresh();
    const a = lib.create("写代码")!;
    const b = lib.create("写代码")!;
    expect(a.name).toBe("写代码");
    expect(b.name).toBe("写代码 2");
    lib.rename(a.id, "备份");
    lib.create("备份");
    expect(lib.playlists.map((p) => p.name).filter((n) => n.startsWith("备份")).sort()).toEqual(["备份", "备份 2"]);
    lib.rename(b.id, "写代码");
    expect(lib.find(b.id)!.name).toBe("写代码");
    lib.create("写代码");
    expect(lib.playlists.filter((p) => p.name.startsWith("写代码")).map((p) => p.name).sort()).toEqual(["写代码", "写代码 2"]); // a 已改名为「备份」，只剩 b 与新建的这个
  });

  it("stamps addedAt on new songs and persists playlist sort", async () => {
    vi.useFakeTimers();
    vi.setSystemTime(1_700_000_000_000);
    const lib = await fresh();
    const p = lib.create("跑步")!;
    lib.addSong(p.id, song("1"));
    const t1 = lib.find(p.id)!.songs[0]!.addedAt;
    expect(t1).toBe(1_700_000_000_000);
    vi.setSystemTime(1_700_000_001_000);
    lib.addSong(p.id, song("2"));
    lib.setSort(p.id, "name");
    await lib.flush();
    const again = await fresh();
    const back = again.find(p.id)!;
    expect(back.sort).toBe("name");
    expect(back.songs.find((s) => s.id === "2")!.addedAt).toBe(1_700_000_001_000);
    vi.useRealTimers();
  });

  it("saves to the sidecar and loads it back", async () => {
    const lib = await fresh();
    const p = lib.create("  跑步  ")!;
    lib.addSong(p.id, song("9"));
    lib.rename(p.id, "夜跑");
    expect(lib.create("   ")).toBeUndefined();
    await nextTick();
    await lib.flush();

    const again = await fresh();
    expect(again.playlists.map((x) => x.name)).toEqual(["我的歌单", "夜跑"]);
    expect(again.find(p.id)!.songs[0]!.id).toBe("9");
  });
});

describe("playlist ids", () => {
  it("never repeat when created in the same millisecond", async () => {
    vi.spyOn(Date, "now").mockReturnValue(1_700_000_000_000);
    try {
      setActivePinia(createPinia());
      const lib = useLibraryStore();
      const a = lib.create("甲")!;
      const b = lib.create("乙")!;
      expect(a.id).not.toBe(b.id);
      lib.rename(b.id, "甲");
      expect(lib.find(a.id)!.name).toBe("甲");
      expect(lib.find(b.id)!.name).toBe("甲 2");
    } finally {
      vi.restoreAllMocks();
    }
  });
});

describe("library writes (H1b)", () => {
  beforeEach(() => {
    mem.clear();
    fake().reset();
  });

  /** Everything queued so far has reached the sidecar. */
  const settle = async (lib: Awaited<ReturnType<typeof fresh>>) => {
    await lib.flush();
  };

  it("makes the default playlist a real row the first time, by the system, and only then", async () => {
    await fresh();
    await vi.waitFor(() => expect(fake().callsOf("create")).toHaveLength(1));
    expect(fake().calls[0]).toMatchObject({ op: "create", id: DEFAULT_ID, by: { actor: "system" } });
    await fresh();
    expect(fake().callsOf("create")).toHaveLength(1);
  });

  it("sends one operation per change and merges a burst of adds into one request", async () => {
    const lib = await fresh();
    const p = lib.create("跑步")!;
    for (const id of ["1", "2", "3"]) lib.addSong(p.id, song(id), { quiet: true });
    lib.rename(p.id, "夜跑");
    lib.setSort(p.id, "name");
    await settle(lib);
    const ops = fake().calls.filter((c) => c.id === p.id);
    expect(ops.map((c) => c.op)).toEqual(["create", "patch", "patch"]);
    // The burst of three adds right after create travels inside the create request.
    expect((ops[0]!.body as { songs: Song[] }).songs.map((s) => s.id)).toEqual(["1", "2", "3"]);
    expect(ops[1]!.body).toEqual({ name: "夜跑" });
    expect(ops[2]!.body).toEqual({ sort: "name" });
  });

  it("adds, removes and reorders by operation, never by rewriting the list", async () => {
    const lib = await fresh();
    const p = lib.create("甲")!;
    await settle(lib);
    fake().calls.length = 0;
    lib.addSong(p.id, song("1"), { quiet: true });
    await settle(lib);
    lib.addSong(p.id, song("2"), { quiet: true });
    lib.addSong(p.id, song("3"), { quiet: true });
    await settle(lib);
    lib.removeSong(p.id, song("1"));
    await settle(lib);
    lib.setSongOrder(p.id, [lib.find(p.id)!.songs[1]!, lib.find(p.id)!.songs[0]!]);
    await settle(lib);
    expect(fake().calls.map((c) => [c.op, c.body])).toEqual([
      ["add", { songs: [expect.objectContaining({ id: "1" })], index: undefined }],
      ["add", { songs: [expect.objectContaining({ id: "2" }), expect.objectContaining({ id: "3" })], index: undefined }],
      ["remove", { keys: ["netease:1"] }],
      ["order", { keys: ["netease:3", "netease:2"] }],
    ]);
    expect(fake().view().find((x) => x.id === p.id)!.songs.map((s) => s.id)).toEqual(["3", "2"]);
    // The removed row is still on the server, deleted.
    expect(fake().rows.find((r) => r.id === p.id)!.songs.filter((r) => r.deletedBy)).toHaveLength(1);
  });

  it("deleting and re-adding is new rows: a deleted playlist's id is never sent again", async () => {
    const lib = await fresh();
    const a = lib.create("歌单")!;
    lib.addSong(a.id, song("1"), { quiet: true });
    await settle(lib);
    lib.remove(a.id);
    const b = lib.create("歌单")!;
    lib.addSong(b.id, song("1"), { quiet: true });
    await settle(lib);
    expect(b.id).not.toBe(a.id);
    expect(fake().rows.filter((r) => r.name === "歌单")).toHaveLength(2);
    expect(fake().rows.find((r) => r.id === a.id)!.deletedBy).toBe("user");
    expect(fake().view().filter((x) => x.name === "歌单")).toHaveLength(1);
  });

  it("puts a removed song back at its old place as a new row", async () => {
    const lib = await fresh();
    const p = lib.create("甲")!;
    for (const id of ["a", "b", "c"]) lib.addSong(p.id, song(id), { quiet: true });
    await settle(lib);
    const gone = lib.find(p.id)!.songs[1]!;
    lib.removeSong(p.id, gone);
    await settle(lib);
    expect(lib.insertSongAt(p.id, gone, 1)).toBe(true);
    await settle(lib);
    expect(fake().view().find((x) => x.id === p.id)!.songs.map((s) => s.id)).toEqual(["a", "b", "c"]);
    expect(fake().rows.find((r) => r.id === p.id)!.songs.filter((r) => r.song.id === "b")).toHaveLength(2);
  });

  it("restorePlaylist is a new playlist at the old index, with the songs as new rows, once", async () => {
    const lib = await fresh();
    lib.create("甲");
    const b = lib.create("乙")!;
    lib.create("丙");
    lib.addSong(b.id, song("1"), { quiet: true });
    await settle(lib);
    const index = lib.playlists.findIndex((p) => p.id === b.id);
    const snap = JSON.parse(JSON.stringify(lib.find(b.id)!));
    lib.remove(b.id);
    await settle(lib);
    expect(lib.restorePlaylist(snap, index)).toBe(true);
    expect(lib.restorePlaylist(snap, index)).toBe(false);
    await settle(lib);
    const names = ["我的歌单", "甲", "乙", "丙"];
    expect(lib.playlists.map((p) => p.name)).toEqual(names);
    expect(lib.playlists[index]!.id).not.toBe(b.id);
    expect(fake().view().map((p) => p.name)).toEqual(names);
    expect(fake().view()[index]!.songs.map((s) => s.id)).toEqual(["1"]);
    expect(fake().rows.find((r) => r.id === b.id)!.deletedBy).toBe("user");
  });

  it("attributes changes to whoever they are made for, and the user otherwise", async () => {
    const lib = await fresh();
    const p = lib.create("甲")!;
    lib.as({ session: "sess1" }, () => lib.addSong(p.id, song("1"), { quiet: true }));
    lib.as({ actor: "mcp:Cursor" }, () => lib.addSong(p.id, song("2"), { quiet: true }));
    lib.addSong(p.id, song("3"), { quiet: true });
    lib.as({ session: "sess2" }, () => lib.rename(p.id, "乙"));
    await settle(lib);
    const mine = fake().calls.filter((c) => c.id === p.id);
    expect(mine.map((c) => [c.op, c.by])).toEqual([
      ["create", undefined],
      ["add", { session: "sess1" }],
      ["add", { actor: "mcp:Cursor" }],
      ["add", undefined],
      ["patch", { session: "sess2" }],
    ]);
    // `as` restores the previous attribution, also when the callback throws.
    expect(() =>
      lib.as({ session: "x" }, () => {
        throw new Error("boom");
      }),
    ).toThrow();
    lib.addSong(p.id, song("9"), { quiet: true });
    await settle(lib);
    expect(fake().calls.at(-1)!.by).toBeUndefined();
  });

  it("a failed write reloads what the sidecar has and tells the user", async () => {
    const lib = await fresh();
    await settle(lib);
    fake().failNext();
    const p = lib.create("会丢")!;
    lib.addSong(p.id, song("1"), { quiet: true });
    await settle(lib);
    await vi.waitFor(() => expect(lib.playlists.map((x) => x.name)).toEqual(["我的歌单"]));
  });
});
