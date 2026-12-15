import type { Song } from "../api";

export type PlaylistSort = "default" | "added" | "name" | "artist" | "duration";

export const PLAYLIST_SORTS: { value: PlaylistSort; label: string }[] = [
  { value: "default", label: "默认顺序" },
  { value: "added", label: "最近添加" },
  { value: "name", label: "歌名" },
  { value: "artist", label: "歌手" },
  { value: "duration", label: "时长" },
];

const VALID = new Set<string>(PLAYLIST_SORTS.map((o) => o.value));

export function normalizePlaylistSort(raw?: string | null): PlaylistSort {
  const s = (raw ?? "").trim();
  return VALID.has(s) ? (s as PlaylistSort) : "default";
}

export function playlistSortLabel(sort?: string | null): string {
  return PLAYLIST_SORTS.find((o) => o.value === normalizePlaylistSort(sort))?.label ?? "默认顺序";
}

export const songRowKey = (s: Song) => `${s.source}:${s.id}`;

/** Display order only; storage order is unchanged. Stable for equal keys. */
export function sortPlaylistSongs(songs: Song[], sort?: string | null): Song[] {
  const mode = normalizePlaylistSort(sort);
  if (mode === "default" || songs.length < 2) return songs;
  const indexed = songs.map((song, index) => ({ song, index }));
  const cmpIndex = (a: { index: number }, b: { index: number }) => a.index - b.index;
  switch (mode) {
    case "added":
      indexed.sort((a, b) => {
        const ta = a.song.addedAt;
        const tb = b.song.addedAt;
        const ha = typeof ta === "number" && ta > 0;
        const hb = typeof tb === "number" && tb > 0;
        if (ha && hb && ta !== tb) return tb - ta;
        if (ha !== hb) return ha ? -1 : 1;
        return cmpIndex(a, b);
      });
      break;
    case "name":
      indexed.sort((a, b) => cmpText(a.song.name, b.song.name) || cmpIndex(a, b));
      break;
    case "artist":
      indexed.sort((a, b) => cmpText(a.song.artist, b.song.artist) || cmpIndex(a, b));
      break;
    case "duration":
      indexed.sort((a, b) => cmpDuration(a.song.duration, b.song.duration) || cmpIndex(a, b));
      break;
  }
  return indexed.map((x) => x.song);
}

function cmpText(a?: string, b?: string): number {
  const ta = (a ?? "").trim();
  const tb = (b ?? "").trim();
  if (!ta && !tb) return 0;
  if (!ta) return 1;
  if (!tb) return -1;
  return ta.localeCompare(tb, "zh");
}

function cmpDuration(a?: number, b?: number): number {
  const da = typeof a === "number" && a > 0 ? a : 0;
  const db = typeof b === "number" && b > 0 ? b : 0;
  if (!da && !db) return 0;
  if (!da) return 1;
  if (!db) return -1;
  return da - db;
}

/** Among agent-highlighted keys, the one that appears first in the current sort order. */
export function pickFocusKey(songs: Song[], sort: string | null | undefined, addedKeys: string[]): string | undefined {
  if (!addedKeys.length) return undefined;
  const want = new Set(addedKeys);
  const ordered = sortPlaylistSongs(songs, sort);
  for (const s of ordered) {
    const k = songRowKey(s);
    if (want.has(k)) return k;
  }
  return addedKeys[0];
}