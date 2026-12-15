/**
 * How each tool's result reads in the conversation. Pure: components draw the view this returns.
 * JSON only ever appears under 「原始结果」; a tool nobody wrote a view for falls back to a key–value
 * summary. Every tool the sidecar offers the app must be in RESULT_VIEWS (resultView.test.ts checks
 * it against the sidecar's tools_list_app snapshot).
 */
import type { Song } from "../api";
import { sessionReadText } from "./agentStream";

export type ViewKind =
  | "songs"
  | "nowplaying"
  | "collections"
  | "platforms"
  | "downloads"
  | "lyrics"
  | "receipt"
  | "showcase"
  | "finds"
  | "kv";

/** Tool → the view its result gets. One table; the test walks it. */
export const RESULT_VIEWS: Record<string, ViewKind> = {
  search_songs: "songs",
  find_songs: "finds",
  get_toplist_songs: "songs",
  get_playlist_songs: "songs",
  get_album_songs: "songs",
  get_my_playlist: "songs",
  get_recent_plays: "songs",
  get_now_playing: "nowplaying",
  list_toplists: "collections",
  search_playlists: "collections",
  search_albums: "collections",
  list_my_playlists: "collections",
  list_platforms: "platforms",
  list_downloads: "downloads",
  get_lyrics: "lyrics",
  create_playlist: "receipt",
  add_to_playlist: "receipt",
  remove_from_playlist: "receipt",
  reorder_playlist: "receipt",
  rename_playlist: "receipt",
  delete_playlist: "receipt",
  play: "receipt",
  playback_control: "receipt",
  download_songs: "receipt",
  retry_download: "receipt",
  show_songs: "showcase",
  list_sessions: "receipt",
  read_session: "receipt",
  list_plugins: "receipt",
  inspect_plugin: "receipt",
  install_plugin: "receipt",
  set_plugin_enabled: "receipt",
  uninstall_plugin: "receipt",
};

const PLUGIN_KIND: Record<string, string> = { install: "可以安装", upgrade: "可以升级", reinstall: "与已装版本相同", downgrade: "比已装版本旧" };

/** Write tools whose arguments carry song_refs: their row, receipt and approval card list the songs. */
export const REF_TOOLS = new Set(["create_playlist", "add_to_playlist", "remove_from_playlist", "reorder_playlist", "play", "download_songs"]);

export type CollectionWhat = "toplist" | "playlist" | "album" | "mine";

export interface CollectionRow {
  id: string;
  name: string;
  cover?: string;
  /** Creator, artist or update cycle. */
  sub?: string;
  count?: number;
  platform: string;
}

export type ReceiptIcon = "heart" | "plus" | "trash" | "swap" | "edit" | "play" | "pause" | "next" | "prev" | "download" | "retry" | "search" | "clock";

export interface DownloadRow {
  id: string;
  title: string;
  status: "queued" | "running" | "done" | "error" | string;
  label: string;
  progress?: number;
  error?: string;
}

/** One row of find_songs: what the assistant asked for → what was found. */
export interface FindRow {
  query: string;
  status: "found" | "unsure" | "missing" | "failed";
  /** 「晴天 — 周杰伦」, or why nothing was found. */
  line: string;
  platform: string;
  song?: Song;
  /** How many alternatives the sidecar also gave. */
  alternatives: number;
}

export type ResultView =
  | { kind: "songs" }
  | { kind: "nowplaying"; text: string; detail: string }
  | { kind: "collections"; what: CollectionWhat; platform: string; rows: CollectionRow[]; empty: string; note?: string }
  | { kind: "platforms"; rows: { id: string; name: string; caps: string[] }[] }
  | { kind: "downloads"; rows: DownloadRow[]; empty: string }
  | { kind: "lyrics"; preview: string[]; text: string; empty?: string }
  | { kind: "receipt"; icon: ReceiptIcon; text: string; detail?: string }
  | { kind: "showcase" }
  | { kind: "finds"; rows: FindRow[]; found: number; missing: number }
  | { kind: "kv"; rows: [string, string][] };

/** Names the arguments only hold ids for. Injected so the function stays pure. */
export interface ViewLookup {
  platform: (id: string) => string;
  playlist: (id: string) => { name: string; cover?: string } | undefined;
}

const noLookup: ViewLookup = { platform: (s) => s, playlist: () => undefined };

function obj(v: unknown): Record<string, unknown> {
  return v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : {};
}
function str(v: unknown): string {
  return typeof v === "string" ? v.trim() : "";
}
function num(v: unknown): number {
  return typeof v === "number" && Number.isFinite(v) ? v : 0;
}
function arr(v: unknown): unknown[] {
  return Array.isArray(v) ? v : [];
}

/** 「晴天 — 周杰伦」. */
export function songLine(s: { name?: unknown; artist?: unknown } | null | undefined): string {
  if (!s) return "";
  const name = str(s.name);
  const artist = str(s.artist);
  if (!name) return "";
  return artist ? `${name} — ${artist}` : name;
}

/** The songs a write touches, for a row or a card: at most `max` lines plus how many more. */
export function songPicks(songs: (Song | null | undefined)[] | undefined, max = 5): { lines: string[]; more: number } {
  const lines = (songs ?? []).map((s) => songLine(s)).filter(Boolean);
  return { lines: lines.slice(0, max), more: Math.max(0, lines.length - max) };
}

/** Number of song_refs in the arguments. */
export function refCount(args: unknown): number {
  return arr(obj(args).song_refs).length;
}

export function fmtClock(sec: number): string {
  const s = Math.max(0, Math.floor(sec));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

const CAPS: [string, string][] = [
  ["search", "搜索"],
  ["toplist", "榜单"],
  ["playlist", "歌单"],
  ["album", "专辑"],
  ["lyrics", "歌词"],
  ["download", "下载"],
];

const DL_LABEL: Record<string, string> = { queued: "排队中", running: "下载中", done: "已完成", error: "失败" };

function collections(what: CollectionWhat, r: Record<string, unknown>, key: string, look: ViewLookup): ResultView {
  const platform = str(r.platform);
  const rows: CollectionRow[] = [];
  for (const raw of arr(r[key])) {
    const x = obj(raw);
    const id = str(x.id) || (typeof x.id === "number" ? String(x.id) : "");
    const name = str(x.name);
    if (!id || !name) continue;
    const plat = str(x.platform) || platform;
    let sub = "";
    let count = 0;
    let cover = str(x.cover);
    if (what === "toplist") {
      sub = str(x.updateFrequency);
      count = num(x.trackCount);
    } else if (what === "mine") {
      count = num(x.count);
      cover = cover || look.playlist(id)?.cover || "";
    } else {
      sub = str(x.creator);
      count = num(x.count);
    }
    rows.push({ id, name, platform: plat, ...(cover ? { cover } : {}), ...(sub ? { sub } : {}), ...(count ? { count } : {}) });
  }
  const empty = { toplist: "这个平台没有榜单", playlist: "没有找到歌单", album: "没有找到专辑", mine: "还没有歌单" }[what];
  const note = str(r.note);
  return { kind: "collections", what, platform, rows, empty, ...(note ? { note } : {}) };
}

function receipt(name: string, a: Record<string, unknown>, r: Record<string, unknown>, look: ViewLookup): ResultView {
  const plName = () => look.playlist(str(a.playlist_id))?.name || "";
  const q = (s: string) => (s ? `「${s}」` : "");
  switch (name) {
    case "create_playlist": {
      const n = num(r.added) || refCount(a);
      return { kind: "receipt", icon: "heart", text: `已创建歌单${q(str(r.name) || str(a.name))}`, ...(n ? { detail: `加入了 ${n} 首` } : {}) };
    }
    case "add_to_playlist": {
      const added = num(r.added);
      const skipped = num(r.skipped);
      if (!added && skipped) return { kind: "receipt", icon: "plus", text: `${q(plName()) || "歌单"}里已经有${skipped > 1 ? "这些" : "这首"}歌了` };
      return { kind: "receipt", icon: "plus", text: `已向${q(plName()) || "歌单"}添加 ${added} 首`, ...(skipped ? { detail: `跳过 ${skipped} 首已有的` } : {}) };
    }
    case "remove_from_playlist":
      return { kind: "receipt", icon: "trash", text: `已从${q(plName()) || "歌单"}移除 ${num(r.removed)} 首` };
    case "reorder_playlist": {
      const note = str(r.note);
      const count = num(r.count);
      return {
        kind: "receipt",
        icon: "swap",
        text: `已调整${q(plName()) || "歌单"}的顺序`,
        ...(note ? { detail: note } : count ? { detail: `共 ${count} 首` } : {}),
      };
    }
    case "rename_playlist":
      return { kind: "receipt", icon: "edit", text: `歌单已改名为${q(str(r.name) || str(a.name))}` };
    case "delete_playlist":
      return { kind: "receipt", icon: "trash", text: plName() ? `已删除歌单${q(plName())}` : "已删除歌单" };
    case "play": {
      const now = obj(r.now_playing);
      const n = num(r.count) || refCount(a);
      const mode = str(r.mode) || str(a.mode);
      if (str(now.name)) {
        const platform = str(now.platform) ? look.platform(str(now.platform)) : "";
        return {
          kind: "receipt",
          icon: "play",
          text: `正在播放「${songLine(now)}」`,
          ...(str(now.note) ? { detail: str(now.note) } : platform ? { detail: platform } : {}),
        };
      }
      if (mode === "next") return { kind: "receipt", icon: "next", text: `已把 ${n} 首插到下一首` };
      if (mode === "append") return { kind: "receipt", icon: "play", text: `已把 ${n} 首加到播放队列` };
      return { kind: "receipt", icon: "play", text: n > 1 ? `开始播放这 ${n} 首` : "已开始播放" };
    }
    case "playback_control": {
      const action = str(a.action);
      if (action === "pause") return { kind: "receipt", icon: "pause", text: "已暂停" };
      if (action === "next") return { kind: "receipt", icon: "next", text: "已切到下一首" };
      if (action === "previous") return { kind: "receipt", icon: "prev", text: "已切到上一首" };
      return { kind: "receipt", icon: str(r.state) === "paused" ? "pause" : "play", text: str(r.state) === "paused" ? "没有可继续的歌" : "已继续播放" };
    }
    case "download_songs": {
      const rows = arr(r.results).map(obj);
      const by = (s: string) => rows.filter((x) => str(x.status) === s).length;
      const queued = by("queued");
      const parts = [by("exists") ? `${by("exists")} 首已下载过` : "", by("mapping_required") ? `${by("mapping_required")} 首要先在「待映射」确认版本` : "", by("error") ? `${by("error")} 首失败` : ""].filter(Boolean);
      const text = queued ? `${queued} 首已加入下载` : rows.length ? "没有新的下载" : "已加入下载";
      return { kind: "receipt", icon: "download", text, ...(parts.length ? { detail: parts.join(" · ") } : {}) };
    }
    case "retry_download":
      return { kind: "receipt", icon: "retry", text: "已重新加入下载" };
    case "list_sessions": {
      const n = arr(r.sessions).length;
      const query = str(a.query);
      return { kind: "receipt", icon: "search", text: n ? `查了往期会话：${n} 个` : "没有找到往期会话", ...(query ? { detail: `关键词「${query}」` } : {}) };
    }
    case "read_session": {
      const more = num(r.next_from);
      const total = num(r.total);
      return { kind: "receipt", icon: "clock", text: sessionReadText(r), ...(total ? { detail: more ? `共 ${total} 条，后面还有` : `共 ${total} 条` } : {}) };
    }
    case "list_plugins": {
      const list = arr(r.plugins).map(obj);
      const off = list.filter((p) => p.enabled !== true).length;
      return { kind: "receipt", icon: "search", text: list.length ? `已安装 ${list.length} 个音源插件` : "还没有安装音源插件", ...(off ? { detail: `${off} 个已停用` } : {}) };
    }
    case "inspect_plugin":
      return { kind: "receipt", icon: "search", text: `检查了音源插件「${str(r.name) || str(r.id)}」${str(r.version) ? ` ${str(r.version)}` : ""}`, ...(str(r.kind) ? { detail: PLUGIN_KIND[str(r.kind)] ?? "" } : {}) };
    case "install_plugin": {
      const p = obj(r.installed);
      const kind = str(p.kind);
      return { kind: "receipt", icon: "plus", text: `${kind === "upgrade" ? "已升级" : "已安装"}音源插件「${str(p.name) || str(p.id)}」${str(p.version) ? ` ${str(p.version)}` : ""}` };
    }
    case "set_plugin_enabled": {
      const p = obj(r.plugin);
      return { kind: "receipt", icon: "edit", text: `${p.enabled === true ? "已启用" : "已停用"}音源插件「${str(p.name) || str(a.plugin_id)}」` };
    }
    case "uninstall_plugin":
      return { kind: "receipt", icon: "trash", text: str(r.message) || "已卸载音源插件" };
    default:
      return { kind: "receipt", icon: "play", text: "已完成" };
  }
}

function finds(r: Record<string, unknown>, look: ViewLookup): ResultView {
  const rows: FindRow[] = arr(r.results).map((raw) => {
    const x = obj(raw);
    const query = str(x.query);
    const song = obj(x.song);
    const alternatives = arr(x.alternatives).length;
    if (x.failed === true) return { query, status: "failed", line: "平台暂时无法访问", platform: "", alternatives };
    if (!str(song.name)) return { query, status: "missing", line: "没找到", platform: "", alternatives };
    const plat = str(song.platform) || str(song.source);
    return {
      query,
      status: x.unsure === true ? "unsure" : "found",
      line: songLine(song),
      platform: plat ? look.platform(plat) : "",
      song: song as unknown as Song,
      alternatives,
    };
  });
  const found = rows.filter((x) => x.status === "found" || x.status === "unsure").length;
  return { kind: "finds", rows, found, missing: rows.length - found };
}

/** A result nobody wrote a view for: its top-level fields, each as a short readable value. */
export function kvRows(result: unknown, max = 8): [string, string][] {
  if (result === null || result === undefined) return [];
  if (typeof result !== "object") return [["结果", String(result)]];
  if (Array.isArray(result)) return [["结果", `${result.length} 项`]];
  const out: [string, string][] = [];
  for (const [k, v] of Object.entries(result as Record<string, unknown>)) {
    if (out.length >= max) break;
    let text: string;
    if (v === null || v === undefined) continue;
    if (typeof v === "string") text = v.length > 80 ? `${v.slice(0, 79)}…` : v;
    else if (typeof v === "number" || typeof v === "boolean") text = typeof v === "boolean" ? (v ? "是" : "否") : String(v);
    else if (Array.isArray(v)) text = `${v.length} 项`;
    else {
      const o = v as Record<string, unknown>;
      text = str(o.name) || `${Object.keys(o).length} 个字段`;
    }
    out.push([k, text]);
  }
  return out;
}

export function resultView(name: string, args: unknown, result: unknown, look: ViewLookup = noLookup): ResultView {
  const a = obj(args);
  const r = obj(result);
  switch (RESULT_VIEWS[name]) {
    case "songs":
      return { kind: "songs" };
    case "showcase":
      return { kind: "showcase" };
    case "finds":
      return finds(r, look);
    case "nowplaying": {
      const song = obj(r.song);
      if (!str(song.name)) return { kind: "nowplaying", text: "现在没有在放歌", detail: num(r.queue_total) ? `队列里有 ${num(r.queue_total)} 首` : "" };
      const pos = typeof r.position_sec === "number" ? fmtClock(r.position_sec) : "";
      const total = num(song.duration) ? fmtClock(num(song.duration)) : "";
      const detail = [r.playing === false ? "已暂停" : "播放中", pos && total ? `${pos} / ${total}` : pos, num(r.queue_total) ? `队列 ${num(r.queue_total)} 首` : ""];
      return { kind: "nowplaying", text: `「${songLine(song)}」`, detail: detail.filter(Boolean).join(" · ") };
    }
    case "collections": {
      if (name === "list_toplists") return collections("toplist", r, "toplists", look);
      if (name === "search_albums") return collections("album", r, "albums", look);
      if (name === "list_my_playlists") return collections("mine", r, "playlists", look);
      return collections("playlist", r, "playlists", look);
    }
    case "platforms": {
      const rows = arr(r.platforms)
        .map(obj)
        .filter((p) => str(p.id))
        .map((p) => {
          const caps = obj(p.caps);
          return { id: str(p.id), name: str(p.name) || look.platform(str(p.id)), caps: CAPS.filter(([k]) => caps[k] === true).map(([, l]) => l) };
        });
      return { kind: "platforms", rows };
    }
    case "downloads": {
      const rows: DownloadRow[] = arr(r.downloads)
        .map(obj)
        .map((d) => {
          const status = str(d.status);
          const p = num(d.progress);
          const pct = p > 1 ? Math.round(p) : Math.round(p * 100);
          const label = status === "running" && pct ? `${pct}%` : status === "error" ? str(d.error) || "失败" : DL_LABEL[status] ?? status;
          return {
            id: str(d.id),
            title: songLine(obj(d.song)) || str(d.file) || "未知歌曲",
            status,
            label,
            ...(status === "running" ? { progress: Math.min(100, pct) } : {}),
          };
        });
      const filter = str(a.status);
      return { kind: "downloads", rows, empty: filter ? `没有${DL_LABEL[filter] ?? ""}的下载` : "还没有下载记录" };
    }
    case "lyrics": {
      const text = str(r.text);
      if (!text) return { kind: "lyrics", preview: [], text: "", empty: str(r.note) || "这首歌没有歌词" };
      const lines = text.split("\n").map((l) => l.trim()).filter(Boolean);
      return { kind: "lyrics", preview: lines.slice(0, 4), text };
    }
    case "receipt":
      return receipt(name, a, r, look);
    default:
      return { kind: "kv", rows: kvRows(result) };
  }
}

/** The view a collection row opens in the workspace. */
export function collectionTarget(what: CollectionWhat, row: CollectionRow):
  | { tab: "toplists"; platform: string; id: string }
  | { tab: "playlists"; id: string }
  | { tab: "collection"; kind: "playlist" | "album"; platform: string; id: string } {
  if (what === "toplist") return { tab: "toplists", platform: row.platform, id: row.id };
  if (what === "mine") return { tab: "playlists", id: row.id };
  return { tab: "collection", kind: what, platform: row.platform, id: row.id };
}
