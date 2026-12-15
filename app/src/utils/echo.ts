/** Which workspace tab an agent action shows up in, and when it may take the focus. Pure. */

export type WsTab = "now" | "playlists" | "toplists" | "downloads" | "pending";

export const WS_TABS: { id: WsTab; label: string }[] = [
  { id: "now", label: "正在播放" },
  { id: "playlists", label: "歌单" },
  { id: "toplists", label: "榜单" },
  { id: "downloads", label: "下载" },
  { id: "pending", label: "待确认" },
];

/** Tools whose effect is echoed (the workspace switches by itself). Pure lookups are not here. */
const ECHO: Record<string, WsTab> = {
  create_playlist: "playlists",
  add_to_playlist: "playlists",
  remove_from_playlist: "playlists",
  reorder_playlist: "playlists",
  rename_playlist: "playlists",
  delete_playlist: "playlists",
  play: "now",
  playback_control: "now",
  download_songs: "downloads",
  retry_download: "downloads",
  get_toplist_songs: "toplists",
  list_toplists: "toplists",
};

/** Lookups that are not echoed but can still be opened from a step with 「在音乐区查看」. */
const REVEAL: Record<string, WsTab> = {
  ...ECHO,
  get_my_playlist: "playlists",
  list_my_playlists: "playlists",
  get_now_playing: "now",
  list_downloads: "downloads",
};

/** Window commands (stores/agent.ts) → the tool that sent them. */
export const OP_TOOL: Record<string, string> = {
  "playlist.create": "create_playlist",
  "playlist.add": "add_to_playlist",
  "playlist.remove": "remove_from_playlist",
  "playlist.reorder": "reorder_playlist",
  "playlist.rename": "rename_playlist",
  "playlist.delete": "delete_playlist",
  "player.play": "play",
  "player.control": "playback_control",
};

export function echoTab(tool: string): WsTab | null {
  return ECHO[tool] ?? null;
}

export function revealTab(tool: string): WsTab | null {
  return REVEAL[tool] ?? null;
}

/** The user touched the workspace this recently: do not take it away from them. */
export const BUSY_MS = 5000;

export function isBusy(now: number, lastTouch: number): boolean {
  return lastTouch > 0 && now - lastTouch < BUSY_MS;
}

/** Switch to the tab, or (user busy) only mark it with a dot. null: nothing to echo. */
export function decideEcho(tool: string, now: number, lastTouch: number): { switchTo: WsTab } | { dot: WsTab } | null {
  const tab = echoTab(tool);
  if (!tab) return null;
  return isBusy(now, lastTouch) ? { dot: tab } : { switchTo: tab };
}

function obj(v: unknown): Record<string, unknown> {
  return v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : {};
}
function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

/** What to open in the tab: the playlist, or the chart. */
export interface EchoTarget {
  playlistId?: string;
  toplist?: { platform: string; id?: string };
}

export function echoTarget(tool: string, args: unknown, result: unknown): EchoTarget {
  const a = obj(args);
  const r = obj(result);
  switch (revealTab(tool)) {
    case "playlists": {
      if (tool === "delete_playlist" || tool === "list_my_playlists") return {};
      const id = str(a.playlist_id) || str(r.id);
      return id ? { playlistId: id } : {};
    }
    case "toplists": {
      const platform = str(a.platform) || str(r.platform);
      if (!platform) return {};
      return { toplist: tool === "get_toplist_songs" && str(a.id) ? { platform, id: str(a.id) } : { platform } };
    }
    default:
      return {};
  }
}

export function who(source?: string): string {
  return source === "app" ? "助手" : "外部 agent";
}

/** The banner line: 「助手刚刚：添加了 3 首」. */
export function bannerText(source: string | undefined, what: string): string {
  return `${who(source)}${source === "app" ? "" : " "}刚刚：${what}`;
}
