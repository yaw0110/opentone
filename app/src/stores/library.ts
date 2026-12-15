import { defineStore } from "pinia";
import { computed, ref } from "vue";
import {
  addPlaylistSongs,
  createPlaylist,
  deletePlaylist,
  getLibrary,
  patchPlaylist,
  removePlaylistSongs,
  setPlaylistOrder,
  type PlaylistSort,
  type Song,
  type UserPlaylist,
  type WriteBy,
} from "../api";
import { normalizePlaylistSort, pickFocusKey } from "../utils/playlistSort";
import { withRetry } from "../utils/saver";
import { toast } from "./toast";

export type { UserPlaylist };

export const DEFAULT_ID = "default";

/** Blank create/rename input and showcase cards with no title. */
export const PLAYLIST_NAME_FALLBACK = "推荐歌曲";

const songKey = (s: Song) => `${s.source}:${s.id}`;

/** 「适合写代码」 taken → 「适合写代码 2」. `except` is the playlist being renamed (same name is ok). */
export function uniquePlaylistName(base: string, taken: string[], except?: string): string {
  const name = base.trim() || PLAYLIST_NAME_FALLBACK;
  const set = new Set(taken.filter((n) => n !== except));
  if (!set.has(name)) return name;
  for (let i = 2; ; i++) if (!set.has(`${name} ${i}`)) return `${name} ${i}`;
}

/** Keep only Song fields: merged search rows carry `sources`/`platforms` we don't want persisted. */
export function plainSong(s: Song): Song {
  const { id, name, artist, album, duration, cover, link, source, platform, ext, extra, playable, vip, is_vip, addedAt } = s;
  return { id, name, artist, album, duration, cover, link, source, platform, ext, extra, playable, vip, is_vip, addedAt };
}

function stampPlain(s: Song): Song {
  const out = plainSong(s);
  if (out.addedAt == null) out.addedAt = Date.now();
  return out;
}

function withDefault(lists: UserPlaylist[]): UserPlaylist[] {
  const norm = lists.map((p) => ({ ...p, sort: normalizePlaylistSort(p.sort) }));
  if (norm.some((p) => p.id === DEFAULT_ID)) return norm;
  return [{ id: DEFAULT_ID, name: "我的歌单", songs: [], createdAt: 0, sort: "default" }, ...norm];
}

const APP_ECHO_MS = 2600;

/**
 * One write to the sidecar. The queue sends them in order, one at a time; consecutive adds (or
 * removes) to the same playlist by the same caller that have not left yet travel as one request.
 */
type Op =
  | { kind: "create"; id: string; name: string; sort: PlaylistSort; createdAt: number; songs: Song[]; index?: number; by?: WriteBy }
  | { kind: "patch"; id: string; patch: { name?: string; sort?: PlaylistSort }; by?: WriteBy }
  | { kind: "delete"; id: string; by?: WriteBy }
  | { kind: "add"; id: string; songs: Song[]; index?: number; by?: WriteBy }
  | { kind: "remove"; id: string; keys: string[]; by?: WriteBy }
  | { kind: "order"; id: string; keys: string[]; by?: WriteBy };

const sameBy = (a?: WriteBy, b?: WriteBy) => (a?.session ?? "") === (b?.session ?? "") && (a?.actor ?? "") === (b?.actor ?? "");

function sendOp(op: Op) {
  switch (op.kind) {
    case "create":
      return createPlaylist(
        { id: op.id, name: op.name, sort: op.sort, createdAt: op.createdAt, ...(op.songs.length ? { songs: op.songs } : {}), ...(op.index != null ? { index: op.index } : {}) },
        op.by,
      );
    case "patch":
      return patchPlaylist(op.id, op.patch, op.by);
    case "delete":
      return deletePlaylist(op.id, op.by);
    case "add":
      return addPlaylistSongs(op.id, op.songs, op.index, op.by);
    case "remove":
      return removePlaylistSongs(op.id, op.keys, op.by);
    case "order":
      return setPlaylistOrder(op.id, op.keys, op.by);
  }
}

export type LibraryAppEcho = { playlistId: string; added: string[]; focusKey?: string; focusTick: number; at: number };

export const useLibraryStore = defineStore("library", () => {
  const playlists = ref<UserPlaylist[]>(withDefault([]));
  /** Brief highlight when jumping to a playlist from an agent toast in App mode. */
  const appEcho = ref<LibraryAppEcho | null>(null);
  let appEchoTimer: ReturnType<typeof setTimeout> | undefined;
  /** Set once the sidecar copy is loaded; edits before that are not sent (the load replaces them). */
  const loaded = ref(false);

  // ---- writes: one operation per change, in order ----
  const queue: Op[] = [];
  let draining: Promise<void> | undefined;
  /** Who the changes made right now are for (see `as`). Read when an operation is queued. */
  let currentBy: WriteBy | undefined;

  /** Run `fn` with every library change it makes attributed to `by` (the assistant's session, an outside agent…). */
  function as<T>(by: WriteBy | undefined, fn: () => T): T {
    const before = currentBy;
    currentBy = by;
    try {
      return fn();
    } finally {
      currentBy = before;
    }
  }

  function push(op: Op) {
    if (!loaded.value) return;
    op.by = currentBy;
    const tail = queue[queue.length - 1];
    if (tail && tail.id === op.id && sameBy(tail.by, op.by)) {
      if (op.kind === "add" && op.index == null && (tail.kind === "add" || tail.kind === "create") && tail.index == null) {
        tail.songs.push(...op.songs);
        return;
      }
      if (op.kind === "remove" && tail.kind === "remove") {
        tail.keys.push(...op.keys);
        return;
      }
    }
    queue.push(op);
    // After the caller's synchronous burst, so that burst can still be merged above.
    draining ??= Promise.resolve().then(drain);
  }

  async function drain() {
    let failed = false;
    while (queue.length) {
      const op = queue.shift()!;
      try {
        await sendOp(op);
      } catch {
        failed = true;
        queue.length = 0; // later operations were built on this one
      }
    }
    draining = undefined;
    if (failed) {
      toast("歌单没有保存成功，已按已保存的内容重新载入", { kind: "warn" });
      await reload();
    }
  }

  /** Resolves when everything queued so far has been sent. */
  function flush(): Promise<void> {
    return draining ?? Promise.resolve();
  }

  async function reload() {
    try {
      playlists.value = withDefault(await getLibrary());
    } catch {
      /* the sidecar is unreachable; what is on screen stays */
    }
  }

  /** One in-flight load, so an agent command cannot overwrite a load that has not finished. */
  let loading: Promise<void> | undefined;

  /** Load from the sidecar DB. */
  async function init() {
    if (loaded.value) return;
    if (!loading) {
      loading = (async () => {
        const lists = await withRetry(getLibrary);
        if (!loaded.value) {
          playlists.value = withDefault(lists);
          loaded.value = true;
          // The default playlist exists on screen from the start; make it a real row the first time.
          if (!lists.some((p) => p.id === DEFAULT_ID)) {
            as({ actor: "system" }, () => push({ kind: "create", id: DEFAULT_ID, name: "我的歌单", sort: "default", createdAt: 0, songs: [], index: 0 }));
          }
        }
      })().finally(() => {
        loading = undefined;
      });
    }
    await loading;
  }

  const find = (id: string) => playlists.value.find((p) => p.id === id);

  /** Ids handed out this session, deleted playlists' included: an id is never reused (the sidecar keeps deleted rows). */
  const usedIds = new Set<string>();

  /** Two creates in the same millisecond (agent batch, tests) must not share an id: undo and find go by id. */
  function freshId() {
    let id = `u${Date.now().toString(36)}`;
    for (let i = 2; find(id) || usedIds.has(id); i++) id = `u${Date.now().toString(36)}${i}`;
    usedIds.add(id);
    return id;
  }

  function create(name: string): UserPlaylist | undefined {
    if (!name.trim()) return;
    const n = uniquePlaylistName(name, playlists.value.map((p) => p.name));
    const id = freshId();
    const p: UserPlaylist = { id, name: n, songs: [], createdAt: Date.now(), sort: "default" };
    playlists.value.push(p);
    push({ kind: "create", id, name: n, sort: "default", createdAt: p.createdAt, songs: [] });
    return p;
  }

  function rename(id: string, name: string) {
    const p = find(id);
    if (!p || !name.trim()) return;
    p.name = uniquePlaylistName(name, playlists.value.map((x) => x.name), p.name);
    push({ kind: "patch", id, patch: { name: p.name } });
  }

  /** Inserts when the song is not already in the list; returns false if duplicate. */
  function insertSongAt(id: string, song: Song, index: number): boolean {
    const p = find(id);
    if (!p) return false;
    const k = songKey(song);
    if (p.songs.some((s) => songKey(s) === k)) return false;
    const at = Math.min(Math.max(index, 0), p.songs.length);
    const stamped = stampPlain(song);
    p.songs.splice(at, 0, stamped);
    // A removed row never comes back: putting the song back is a new row at its old position.
    push({ kind: "add", id, songs: [stamped], index: at });
    return true;
  }

  /** Old id → the id its playlist was given when it was put back, so undoing twice does nothing the second time. */
  const restoredAs = new Map<string, string>();

  /**
   * Puts a deleted playlist back as a NEW playlist (new id, new rows) at its old position: deleted rows are never revived.
   * Returns false when it was already put back.
   */
  function restorePlaylist(playlist: UserPlaylist, index: number): boolean {
    const again = restoredAs.get(playlist.id);
    if (find(playlist.id) || (again && find(again))) return false;
    const at = Math.min(Math.max(index, 0), playlists.value.length);
    const copy = JSON.parse(JSON.stringify(playlist)) as UserPlaylist;
    copy.name = uniquePlaylistName(copy.name, playlists.value.map((p) => p.name));
    copy.id = freshId();
    restoredAs.set(playlist.id, copy.id);
    playlists.value.splice(at, 0, copy);
    push({ kind: "create", id: copy.id, name: copy.name, sort: normalizePlaylistSort(copy.sort), createdAt: copy.createdAt, songs: copy.songs.map(plainSong), index: at });
    return true;
  }

  /** Puts the songs in this order (a reorder, or undoing one). Only positions change. */
  function setSongOrder(id: string, songs: Song[]) {
    const p = find(id);
    if (!p) return;
    p.songs = songs;
    push({ kind: "order", id, keys: songs.map(songKey) });
  }

  /** Undo reorder: keys still in the list match `beforeKeys` order; songs added later stay at the end. */
  function restoreSongOrder(id: string, beforeKeys: string[]) {
    const p = find(id);
    if (!p) return;
    const before = new Set(beforeKeys);
    const byKey = new Map(p.songs.map((s) => [songKey(s), s]));
    const head: Song[] = [];
    for (const k of beforeKeys) {
      const s = byKey.get(k);
      if (s) head.push(s);
    }
    const tail = p.songs.filter((s) => !before.has(songKey(s)));
    setSongOrder(id, [...head, ...tail]);
  }

  function remove(id: string) {
    if (id === DEFAULT_ID) return;
    playlists.value = playlists.value.filter((p) => p.id !== id);
    push({ kind: "delete", id });
  }

  /** Returns false when the song is already in the playlist. `quiet` skips the per-song toast. */
  function addSong(id: string, song: Song, opts?: { quiet?: boolean }): boolean {
    const p = find(id);
    if (!p) return false;
    const k = songKey(song);
    if (p.songs.some((s) => songKey(s) === k)) {
      if (!opts?.quiet) toast(`「${song.name}」已在「${p.name}」中`);
      return false;
    }
    const stamped = stampPlain(song);
    p.songs.push(stamped);
    push({ kind: "add", id, songs: [stamped] });
    if (!opts?.quiet) toast(`已添加到「${p.name}」`, { kind: "success", ms: 2000 });
    return true;
  }

  function removeSong(id: string, song: Song) {
    const p = find(id);
    if (!p) return;
    const before = p.songs.length;
    p.songs = p.songs.filter((s) => songKey(s) !== songKey(song));
    if (p.songs.length < before) push({ kind: "remove", id, keys: [songKey(song)] });
  }

  function contains(id: string, song: Song) {
    return !!find(id)?.songs.some((s) => songKey(s) === songKey(song));
  }

  const savedKeys = computed(() => new Set(playlists.value.flatMap((p) => p.songs.map(songKey))));

  /** In any playlist. Merged search rows count if any of their platform versions is saved. */
  function isSaved(song: Song & { sources?: Song[] }) {
    return savedKeys.value.has(songKey(song)) || !!song.sources?.some((s) => savedKeys.value.has(songKey(s)));
  }

  /** Anchor for the global "add to playlist" popup (AddToPlaylistMenu). */
  const menu = ref<{ song: Song; anchor: HTMLElement } | null>(null);

  /** Open it by a button: pass the click (its button) or the element to pin it to. */
  function openMenu(song: Song, from: MouseEvent | HTMLElement) {
    const anchor = from instanceof MouseEvent ? (from.currentTarget as HTMLElement) : from;
    menu.value = menu.value?.anchor === anchor ? null : { song, anchor };
  }

  function setSort(id: string, sort: PlaylistSort) {
    const p = find(id);
    if (!p) return;
    p.sort = normalizePlaylistSort(sort) as PlaylistSort;
    push({ kind: "patch", id, patch: { sort: p.sort } });
  }

  function armAppEcho(playlistId: string, added: string[] = []) {
    const p = find(playlistId);
    const tick = Date.now();
    const focusKey = p ? pickFocusKey(p.songs, p.sort, added) : added[0];
    clearTimeout(appEchoTimer);
    appEcho.value = { playlistId, added, focusKey, focusTick: tick, at: tick };
    appEchoTimer = setTimeout(() => (appEcho.value = null), APP_ECHO_MS);
  }

  return {
    playlists,
    loaded,
    init,
    flush,
    as,
    find,
    create,
    rename,
    remove,
    addSong,
    removeSong,
    insertSongAt,
    restorePlaylist,
    setSongOrder,
    restoreSongOrder,
    contains,
    isSaved,
    menu,
    openMenu,
    setSort,
    appEcho,
    armAppEcho,
  };
});
