/** The song-list card show_songs draws in the conversation. Pure: stores come in as arguments. */
import type { Song } from "../api";
import type { ToolItem } from "./agentStream";
import type { QueueOrigin } from "./queue";

import { PLAYLIST_NAME_FALLBACK } from "../stores/library";

export const SHOWCASE_DEFAULT_TITLE = PLAYLIST_NAME_FALLBACK;

/** What the model suggests doing with a card's songs (H1d): validated by the sidecar, drawn as a button, run only when clicked. */
export interface SuggestedAction {
  kind: "save_playlist" | "add_to_playlist" | "play" | "queue" | "download";
  /** save_playlist: the name to give. */
  name?: string;
  /** add_to_playlist: the playlist and its name. */
  playlistId?: string;
  playlistName?: string;
}

export interface Showcase {
  state: "loading" | "error" | "ok";
  title: string;
  note: string;
  songs: Song[];
  actions: SuggestedAction[];
  /**
   * The card's own buttons the model's suggestions did not cover, in the order they go after the
   * suggestions (present_songs' merged row). Absent: the card draws its own three, as before.
   */
  builtins?: SuggestedAction[];
  /**
   * present_songs' card: its own 存为歌单 / 加入歌单 buttons must not make a playlist named after
   * the model's title (the title is text the model chose), so they use CARD_PLAYLIST_NAME.
   */
  actionsHandle?: string;
  /** false: a suggestion already plays the songs, so the card draws no extra 播放全部. */
  playButton?: boolean;
  error?: string;
}

/** The playlist present_songs' own 存为歌单 button makes (the server's cardDefaultPlaylistTitle). */
export const CARD_PLAYLIST_NAME = "推荐歌曲";

const ACTION_KINDS = new Set(["save_playlist", "add_to_playlist", "play", "queue", "download"]);

function actionsOf(raw: unknown): SuggestedAction[] {
  if (!Array.isArray(raw)) return [];
  const out: SuggestedAction[] = [];
  for (const item of raw) {
    const a = obj(item);
    const kind = str(a.kind);
    if (!ACTION_KINDS.has(kind)) continue;
    if (kind === "save_playlist" && !str(a.name)) continue;
    if (kind === "add_to_playlist" && !str(a.playlistId)) continue;
    out.push({
      kind: kind as SuggestedAction["kind"],
      ...(str(a.name) ? { name: str(a.name) } : {}),
      ...(str(a.playlistId) ? { playlistId: str(a.playlistId), playlistName: str(a.playlistName) || "歌单" } : {}),
    });
  }
  return out;
}

function obj(v: unknown): Record<string, unknown> {
  return v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : {};
}
function str(v: unknown): string {
  return typeof v === "string" ? v.trim() : "";
}

function isSong(v: unknown): v is Song {
  const s = obj(v);
  return typeof s.id === "string" && s.id !== "" && typeof s.name === "string" && typeof s.source === "string";
}

/**
 * A card pushed by an outside agent (present_songs): no conversation, no step — the same
 * Showcase shape so SongsCard draws it with the same markup and styles.
 */
export function showcaseOfPresented(p: {
  title?: string;
  note?: string;
  songs?: unknown;
  actions?: unknown;
  builtins?: unknown;
  actions_handle?: unknown;
  play_button?: unknown;
}): Showcase {
  const title = str(p.title) || SHOWCASE_DEFAULT_TITLE;
  const note = str(p.note);
  const songs = Array.isArray(p.songs) ? p.songs.filter(isSong) : [];
  const out: Showcase = { state: "ok", title, note, songs, actions: actionsOf(p.actions) };
  // The server's built-in buttons are bare ({kind}) — actionsOf wants save/add to be named — so
  // keep the kind alone; only the two the card draws (存为歌单 / 加入歌单) are ever sent.
  if (Array.isArray(p.builtins)) {
    out.builtins = p.builtins
      .map((b) => str(obj(b).kind) as SuggestedAction["kind"])
      .filter((k) => k === "save_playlist" || k === "add_to_playlist")
      .map((kind) => ({ kind }));
  }
  if (str(p.actions_handle)) out.actionsHandle = str(p.actions_handle);
  if (p.play_button === false) out.playButton = false;
  return out;
}

/** What the card shows, from the step alone: the stored `ui` result carries whole songs, so it survives a reopen. */
export function showcaseOf(step: ToolItem): Showcase {
  const a = obj(step.arguments);
  const r = obj(step.result);
  const title = str(r.title) || str(a.title) || SHOWCASE_DEFAULT_TITLE;
  const note = str(r.note) || str(a.note);
  if (step.phase !== "done") return { state: "loading", title, note, songs: [], actions: [] };
  if (step.ok === false) {
    const msg = step.error?.code === "cancelled" ? "已取消" : step.error?.message || "没能展示这些歌";
    return { state: "error", title, note, songs: [], actions: [], error: msg };
  }
  const songs = Array.isArray(r.songs) ? r.songs.filter(isSong) : [];
  return { state: "ok", title, note, songs, actions: actionsOf(r.actions) };
}

export interface LibraryLike {
  playlists: { name: string }[];
  create(name: string): { id: string; name: string } | undefined;
  addSong(id: string, song: Song, opts?: { quiet?: boolean }): boolean;
}

/** 「存为歌单」: the same library calls a person makes from the add-to-playlist menu. */
export function saveAsPlaylist(lib: LibraryLike, title: string, songs: Song[]): { id: string; name: string; added: number } | null {
  if (!songs.length) return null;
  const p = lib.create(title);
  if (!p) return null;
  let added = 0;
  for (const s of songs) if (lib.addSong(p.id, s, { quiet: true })) added++;
  return { id: p.id, name: p.name, added };
}

export interface PlayerLike {
  setQueue(songs: Song[], start?: number, autoplay?: boolean, origin?: QueueOrigin): void;
}

/** 播放全部: replace the queue with the card's songs, filed under the conversation (`origin`). */
export function playAll(player: PlayerLike, songs: Song[], origin?: QueueOrigin): boolean {
  if (!songs.length) return false;
  if (origin) player.setQueue(songs, 0, true, origin);
  else player.setQueue(songs, 0);
  return true;
}
