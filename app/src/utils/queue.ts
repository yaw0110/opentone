import type { Song } from "../api";

export type PlayMode = "loop" | "one" | "shuffle";

/** Where a run of queued songs came from. */
export type GroupKind = "session" | "toplist" | "playlist" | "album" | "library" | "recent" | "manual";

/** The source of a group. `key` is what makes two adds "the same source". */
export interface QueueOrigin {
  key: string;
  kind: GroupKind;
  title: string;
}

/** Songs without a known source (a lone search hit, data saved before groups existed). */
export const MANUAL_ORIGIN: QueueOrigin = { key: "manual", kind: "manual", title: "播放队列" };

const KINDS: readonly string[] = ["session", "toplist", "playlist", "album", "library", "recent", "manual"];

/**
 * `groupOf[i]` is the group key of `songs[i]`. Songs of one group are always adjacent, and
 * `groups` lists the groups in the order they appear in the queue (so it has no empty group).
 */
export interface QueueSnapshot {
  songs: Song[];
  currentIndex: number;
  mode: PlayMode;
  shuffleOrder: number[];
  groupOf: string[];
  groups: QueueOrigin[];
}

export interface GroupRange extends QueueOrigin {
  /** First index in `songs`. */
  start: number;
  /** One past the last index. */
  end: number;
}

const songKey = (s: Song) => `${s.source}:${s.id}`;

function shuffled<T>(items: T[]): T[] {
  const out = [...items];
  for (let i = out.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [out[i], out[j]] = [out[j]!, out[i]!];
  }
  return out;
}

function buildShuffleOrder(n: number, keepAt?: number): number[] {
  const order = shuffled(Array.from({ length: n }, (_, i) => i));
  if (keepAt != null && keepAt >= 0 && keepAt < n) {
    const pos = order.indexOf(keepAt);
    if (pos > 0) [order[0], order[pos]] = [order[pos]!, order[0]!];
  }
  return order;
}

/** The groups still used by `groupOf`, in queue order. `extra` supplies/updates metadata. */
function pruneGroups(groupOf: string[], known: QueueOrigin[], extra?: QueueOrigin): QueueOrigin[] {
  const meta = new Map(known.map((g) => [g.key, g]));
  if (extra) meta.set(extra.key, extra);
  const out: QueueOrigin[] = [];
  const seen = new Set<string>();
  for (const k of groupOf) {
    if (seen.has(k)) continue;
    seen.add(k);
    out.push(meta.get(k) ?? { ...MANUAL_ORIGIN, key: k });
  }
  return out;
}

export function createQueue(
  songs: Song[],
  start = 0,
  mode: PlayMode = "loop",
  origin: QueueOrigin = MANUAL_ORIGIN,
): QueueSnapshot {
  const currentIndex = songs.length ? Math.max(0, Math.min(start, songs.length - 1)) : -1;
  return {
    songs: [...songs],
    currentIndex,
    mode,
    shuffleOrder:
      mode === "shuffle" && songs.length ? buildShuffleOrder(songs.length, currentIndex) : [],
    groupOf: songs.map(() => origin.key),
    groups: songs.length ? [{ ...origin }] : [],
  };
}

/** What `Saved` in the player store holds about a queue; groups are missing in data from before Q1. */
export interface SavedQueue {
  songs?: Song[];
  currentIndex?: number;
  mode?: PlayMode;
  groupOf?: unknown;
  groups?: unknown;
}

function validOrigin(g: unknown): g is QueueOrigin {
  if (!g || typeof g !== "object") return false;
  const o = g as Partial<QueueOrigin>;
  return typeof o.key === "string" && o.key !== "" && typeof o.title === "string" && typeof o.kind === "string" && KINDS.includes(o.kind);
}

/** Songs of one key must be adjacent. */
function contiguous(groupOf: string[]): boolean {
  const seen = new Set<string>();
  for (let i = 0; i < groupOf.length; i++) {
    if (i > 0 && groupOf[i] === groupOf[i - 1]) continue;
    if (seen.has(groupOf[i]!)) return false;
    seen.add(groupOf[i]!);
  }
  return true;
}

/**
 * Rebuild a queue from what was saved. Old data (no groups) or groups that don't add up become one
 * "播放队列" group, so the songs and the current index always survive.
 */
export function restoreQueue(saved: SavedQueue): QueueSnapshot {
  const songs = Array.isArray(saved.songs) ? saved.songs : [];
  const q = createQueue(songs, saved.currentIndex ?? -1, saved.mode ?? "loop");
  const gs = saved.groups;
  const of = saved.groupOf;
  if (!songs.length || !Array.isArray(gs) || !Array.isArray(of) || of.length !== songs.length) return q;
  if (!of.every((k) => typeof k === "string") || !gs.every(validOrigin)) return q;
  const keys = of as string[];
  const meta = new Map((gs as QueueOrigin[]).map((g) => [g.key, g]));
  if (!keys.every((k) => meta.has(k)) || !contiguous(keys)) return q;
  return { ...q, groupOf: keys, groups: pruneGroups(keys, gs as QueueOrigin[]) };
}

function shufflePos(q: QueueSnapshot): number {
  return q.shuffleOrder.indexOf(q.currentIndex);
}

export function nextIndex(q: QueueSnapshot): number {
  const n = q.songs.length;
  if (n === 0) return -1;
  if (q.mode === "one") return q.currentIndex;
  if (q.mode === "shuffle" && q.shuffleOrder.length === n) {
    const pos = shufflePos(q);
    if (pos < 0) return q.shuffleOrder[0]!;
    // Past the end of the round: start the same round over (D-07).
    return q.shuffleOrder[(pos + 1) % n]!;
  }
  const next = q.currentIndex + 1;
  if (next < n) return next;
  return q.mode === "loop" ? 0 : -1;
}

/** Where to go when the current song cannot be played: like nextIndex, but never the same song. */
export function nextIndexAfterFailure(q: QueueSnapshot): number {
  const i = nextIndex(q.mode === "one" ? { ...q, mode: "loop" } : q);
  return i === q.currentIndex ? -1 : i;
}

/**
 * Put `songs` at `at`, all in the group `origin`. The caller keeps groups adjacent by choosing `at`
 * inside or at the edge of that group (or at the end of the queue for a new one).
 * In shuffle mode the new songs become the next ones of the round ("next", D-08) or join its end ("end").
 */
function insertMany(
  q: QueueSnapshot,
  at: number,
  songs: Song[],
  origin: QueueOrigin,
  where: "next" | "end",
): QueueSnapshot {
  const k = songs.length;
  if (!k) return q;
  at = Math.max(0, Math.min(at, q.songs.length));
  const all = [...q.songs.slice(0, at), ...songs, ...q.songs.slice(at)];
  const groupOf = [...q.groupOf.slice(0, at), ...songs.map(() => origin.key), ...q.groupOf.slice(at)];
  const currentIndex = q.currentIndex < 0 ? 0 : q.currentIndex >= at ? q.currentIndex + k : q.currentIndex;
  let shuffleOrder: number[] = [];
  if (q.mode === "shuffle") {
    const base = q.shuffleOrder.map((i) => (i >= at ? i + k : i));
    const added = Array.from({ length: k }, (_, i) => at + i);
    if (!base.length) {
      shuffleOrder = buildShuffleOrder(all.length, currentIndex);
    } else if (where === "next") {
      shuffleOrder = base;
      shuffleOrder.splice(shuffleOrder.indexOf(currentIndex) + 1, 0, ...added);
    } else {
      shuffleOrder = [...base, ...shuffled(added)];
    }
  }
  return {
    songs: all,
    currentIndex,
    mode: q.mode,
    shuffleOrder,
    groupOf,
    groups: pruneGroups(groupOf, q.groups, origin),
  };
}

/** Group a song inserted at `at` joins: its neighbour's, so groups stay adjacent. */
function neighbourGroup(q: QueueSnapshot, at: number, fallback: QueueOrigin): QueueOrigin {
  const key = q.groupOf[at > 0 ? at - 1 : 0];
  return (key !== undefined && q.groups.find((g) => g.key === key)) || fallback;
}

/** Insert `song` at `at`, in the group of the song before it. In shuffle mode it becomes the next song of the round (D-08). */
export function insertAt(q: QueueSnapshot, at: number, song: Song, origin: QueueOrigin = MANUAL_ORIGIN): QueueSnapshot {
  at = Math.max(0, Math.min(at, q.songs.length));
  return insertMany(q, at, [song], neighbourGroup(q, at, origin), "next");
}

/**
 * Play `songs` right after the current song, in the current song's group (so groups stay whole).
 * A queue with nothing playing takes them at the end, in the last group; an empty one starts `origin`'s group.
 */
export function insertNext(q: QueueSnapshot, songs: Song[], origin: QueueOrigin = MANUAL_ORIGIN): QueueSnapshot {
  const at = q.currentIndex >= 0 ? q.currentIndex + 1 : q.songs.length;
  if (!q.songs.length) return insertMany(q, 0, songs, origin, "next");
  return insertMany(q, at, songs, neighbourGroup(q, at, origin), "next");
}

export interface AppendResult {
  q: QueueSnapshot;
  /** Songs that went in; the ones the group already had are `skipped`. */
  added: number;
  skipped: number;
  /** The group did not exist before. */
  created: boolean;
  /** The group sits before the current song, so the new songs come round on the next lap. */
  beforeCurrent: boolean;
  origin: QueueOrigin;
  /** Songs in the group now. */
  size: number;
}

/**
 * Append `songs` of source `origin`: at the end of that source's group, or in a new group at the end of the queue.
 * A song the group already holds (same `source:id`) is skipped; other groups don't matter.
 */
export function appendToGroup(q: QueueSnapshot, songs: Song[], origin: QueueOrigin): AppendResult {
  const have = new Set<string>();
  let last = -1;
  q.groupOf.forEach((k, i) => {
    if (k !== origin.key) return;
    have.add(songKey(q.songs[i]!));
    last = i;
  });
  const fresh: Song[] = [];
  for (const s of songs) {
    const key = songKey(s);
    if (have.has(key)) continue;
    have.add(key);
    fresh.push(s);
  }
  const skipped = songs.length - fresh.length;
  const created = last < 0;
  const size = q.groupOf.filter((k) => k === origin.key).length;
  if (!fresh.length) return { q, added: 0, skipped, created: false, beforeCurrent: false, origin, size };
  const at = created ? q.songs.length : last + 1;
  const next = insertMany(q, at, fresh, origin, "end");
  return {
    q: next,
    added: fresh.length,
    skipped,
    created,
    beforeCurrent: !created && q.currentIndex >= 0 && at <= q.currentIndex,
    origin,
    size: size + fresh.length,
  };
}

/** The sentence for the toast after an append. */
export function appendMessage(r: AppendResult): string {
  const t = `「${r.origin.title}」`;
  if (!r.added) return `${t}的歌已经都在队列里了`;
  if (r.created) return `已把${t}（${r.added} 首）加到队列末尾`;
  const skip = r.skipped ? `，${r.skipped} 首已在组里` : "";
  const lap = r.beforeCurrent ? "。这组排在正在播放的歌之前，下一轮才会播到" : "";
  return `已追加到${t}组的末尾（${r.added} 首${skip}）${lap}`;
}

export function prevIndex(q: QueueSnapshot): number {
  const n = q.songs.length;
  if (n === 0) return -1;
  if (q.mode === "one") return q.currentIndex;
  if (q.mode === "shuffle" && q.shuffleOrder.length === n) {
    const pos = shufflePos(q);
    if (pos < 0) return q.shuffleOrder[0]!;
    if (pos > 0) return q.shuffleOrder[pos - 1]!;
    return q.shuffleOrder[n - 1]!;
  }
  const prev = q.currentIndex - 1;
  if (prev >= 0) return prev;
  return q.mode === "loop" ? n - 1 : -1;
}

export function setMode(q: QueueSnapshot, mode: PlayMode): QueueSnapshot {
  if (mode === q.mode) return q;
  const next: QueueSnapshot = { ...q, mode };
  if (mode === "shuffle" && q.songs.length) {
    next.shuffleOrder = buildShuffleOrder(q.songs.length, q.currentIndex);
  } else {
    next.shuffleOrder = [];
  }
  return next;
}

/** Remove the songs in [start, end). The current index moves with them; a removed current song gives way to the song that took its place. */
function removeRange(q: QueueSnapshot, start: number, end: number): QueueSnapshot {
  const k = end - start;
  const songs = q.songs.filter((_, i) => i < start || i >= end);
  const groupOf = q.groupOf.filter((_, i) => i < start || i >= end);
  let currentIndex = q.currentIndex;
  if (currentIndex >= end) currentIndex -= k;
  else if (currentIndex >= start) {
    currentIndex = start;
    if (currentIndex >= songs.length) currentIndex = songs.length - 1;
  }
  if (!songs.length) currentIndex = -1;
  let shuffleOrder = q.shuffleOrder
    .filter((i) => i < start || i >= end)
    .map((i) => (i >= end ? i - k : i));
  if (q.mode === "shuffle" && songs.length && !shuffleOrder.length) {
    shuffleOrder = buildShuffleOrder(songs.length, currentIndex);
  }
  return { songs, currentIndex, mode: q.mode, shuffleOrder, groupOf, groups: pruneGroups(groupOf, q.groups) };
}

export function removeAt(q: QueueSnapshot, at: number): QueueSnapshot {
  if (at < 0 || at >= q.songs.length) return q;
  return removeRange(q, at, at + 1);
}

/** The groups in queue order, with where each one starts and ends. */
export function groupRanges(q: QueueSnapshot): GroupRange[] {
  const out: GroupRange[] = [];
  for (let i = 0; i < q.groupOf.length; i++) {
    const key = q.groupOf[i]!;
    const last = out[out.length - 1];
    if (last && last.key === key) {
      last.end = i + 1;
      continue;
    }
    const meta = q.groups.find((g) => g.key === key) ?? { ...MANUAL_ORIGIN, key };
    out.push({ ...meta, start: i, end: i + 1 });
  }
  return out;
}

/** First index of a group, or -1. */
export function groupStart(q: QueueSnapshot, key: string): number {
  return q.groupOf.indexOf(key);
}

/** Drop a whole group. `removedCurrent` tells the player the song it was playing is gone. */
export function removeGroup(q: QueueSnapshot, key: string): { q: QueueSnapshot; removedCurrent: boolean } {
  const start = groupStart(q, key);
  if (start < 0) return { q, removedCurrent: false };
  let end = start;
  while (end < q.groupOf.length && q.groupOf[end] === key) end++;
  const removedCurrent = q.currentIndex >= start && q.currentIndex < end;
  return { q: removeRange(q, start, end), removedCurrent };
}
