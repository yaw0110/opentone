import type { Song, UserPlaylist, WriteBy } from "../api";

/** Not the real ApiError: this file is imported from inside a vi.mock("../api") factory. */
class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

/**
 * A stand-in for the sidecar's playlist operations, with the same rules: a deleted playlist or song row
 * stays (soft delete), its id can never be used again, a song is live in a playlist at most once, and every
 * call is logged with who it was made for.
 */
export interface FakeSongRow {
  song: Song;
  by: string;
  deletedBy?: string;
}

export interface FakePlaylistRow {
  id: string;
  name: string;
  sort: string;
  createdAt: number;
  createdBy: string;
  deletedBy?: string;
  songs: FakeSongRow[];
}

export interface FakeCall {
  op: "create" | "patch" | "delete" | "add" | "remove" | "order";
  id: string;
  by?: WriteBy;
  body?: Record<string, unknown>;
}

const key = (s: Song) => `${s.source}:${s.id}`;
const who = (by?: WriteBy) => by?.session ?? by?.actor ?? "user";

export function createFakeLibrary() {
  const rows: FakePlaylistRow[] = [];
  const calls: FakeCall[] = [];
  let failNext = false;

  const live = (id: string) => rows.find((p) => p.id === id && !p.deletedBy);
  const log = (c: FakeCall) => {
    calls.push(c);
    if (failNext) {
      failNext = false;
      throw new ApiError(500, "boom");
    }
  };

  function view(): UserPlaylist[] {
    return rows
      .filter((p) => !p.deletedBy)
      .map((p) => ({
        id: p.id,
        name: p.name,
        createdAt: p.createdAt,
        sort: (p.sort || undefined) as UserPlaylist["sort"],
        songs: p.songs.filter((s) => !s.deletedBy).map((s) => structuredClone(s.song)),
      }));
  }

  function addRows(p: FakePlaylistRow, songs: Song[], by: string, index?: number) {
    const added: FakeSongRow[] = [];
    const skipped: string[] = [];
    for (const song of songs) {
      if (p.songs.some((r) => !r.deletedBy && key(r.song) === key(song)) || added.some((r) => key(r.song) === key(song))) {
        skipped.push(key(song));
        continue;
      }
      added.push({ song: structuredClone(song), by });
    }
    if (index != null && index >= 0) {
      const liveIdx = p.songs.map((r, i) => (r.deletedBy ? -1 : i)).filter((i) => i >= 0);
      const at = index < liveIdx.length ? liveIdx[index]! : p.songs.length;
      p.songs.splice(at, 0, ...added);
    } else p.songs.push(...added);
    return { added: added.length, skipped };
  }

  const api = {
    getLibrary: async () => view(),
    createPlaylist: async (
      body: { id: string; name: string; sort?: string; createdAt?: number; songs?: Song[]; index?: number },
      by?: WriteBy,
    ) => {
      log({ op: "create", id: body.id, by, body: structuredClone(body) as Record<string, unknown> });
      if (rows.some((p) => p.id === body.id)) throw new ApiError(409, "playlist id already used");
      const p: FakePlaylistRow = {
        id: body.id,
        name: body.name,
        sort: body.sort && body.sort !== "default" ? body.sort : "",
        createdAt: body.createdAt ?? 0,
        createdBy: who(by),
        songs: [],
      };
      const liveRows = rows.filter((r) => !r.deletedBy);
      const at = body.index != null && body.index >= 0 && body.index < liveRows.length ? rows.indexOf(liveRows[body.index]!) : rows.length;
      rows.splice(at, 0, p);
      addRows(p, body.songs ?? [], who(by));
      return view().find((x) => x.id === body.id)!;
    },
    patchPlaylist: async (id: string, patch: { name?: string; sort?: string }, by?: WriteBy) => {
      log({ op: "patch", id, by, body: patch });
      const p = live(id);
      if (!p) throw new ApiError(404, "没有这个歌单");
      if (patch.name != null) p.name = patch.name;
      if (patch.sort != null) p.sort = patch.sort === "default" ? "" : patch.sort;
    },
    deletePlaylist: async (id: string, by?: WriteBy) => {
      log({ op: "delete", id, by });
      const p = live(id);
      if (!p) throw new ApiError(404, "没有这个歌单");
      p.deletedBy = who(by);
      for (const r of p.songs) if (!r.deletedBy) r.deletedBy = who(by);
    },
    addPlaylistSongs: async (id: string, songs: Song[], index?: number, by?: WriteBy) => {
      log({ op: "add", id, by, body: { songs: structuredClone(songs), index } });
      const p = live(id);
      if (!p) throw new ApiError(404, "没有这个歌单");
      return addRows(p, songs, who(by), index);
    },
    removePlaylistSongs: async (id: string, keys: string[], by?: WriteBy) => {
      log({ op: "remove", id, by, body: { keys: [...keys] } });
      const p = live(id);
      if (!p) throw new ApiError(404, "没有这个歌单");
      let removed = 0;
      for (const r of p.songs) {
        if (!r.deletedBy && keys.includes(key(r.song))) {
          r.deletedBy = who(by);
          removed++;
        }
      }
      return { removed };
    },
    setPlaylistOrder: async (id: string, keys: string[], by?: WriteBy) => {
      log({ op: "order", id, by, body: { keys: [...keys] } });
      const p = live(id);
      if (!p) throw new ApiError(404, "没有这个歌单");
      const liveRows = p.songs.filter((r) => !r.deletedBy);
      const first = keys.map((k) => liveRows.find((r) => key(r.song) === k)).filter((r): r is FakeSongRow => !!r);
      const rest = liveRows.filter((r) => !first.includes(r));
      const dead = p.songs.filter((r) => r.deletedBy);
      p.songs = [...dead, ...first, ...rest];
    },
  };

  return {
    rows,
    calls,
    api,
    view,
    reset() {
      rows.length = 0;
      calls.length = 0;
      failNext = false;
    },
    /** The next operation is logged, then fails with a server error. */
    failNext() {
      failNext = true;
    },
    callsOf: (op: FakeCall["op"]) => calls.filter((c) => c.op === op),
  };
}
