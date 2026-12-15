import type { QueueOrigin } from "./queue";

/** Where a batch of songs came from, as the play queue files it. Keys are what make two adds one source. */

export function toplistOrigin(platform: string, id: string, name?: string): QueueOrigin {
  return { key: `toplist:${platform}:${id}`, kind: "toplist", title: name?.trim() || "榜单" };
}

/** A playlist of the user's. The default one (我的音乐 / 喜欢) is a `library` group. */
export function userPlaylistOrigin(id: string, name: string | undefined, isDefault = false): QueueOrigin {
  return { key: `playlist:${id}`, kind: isDefault ? "library" : "playlist", title: name?.trim() || "我的歌单" };
}

export function platformPlaylistOrigin(platform: string, id: string, name?: string): QueueOrigin {
  return { key: `playlist:${platform}:${id}`, kind: "playlist", title: name?.trim() || "歌单" };
}

export function albumOrigin(platform: string, id: string, name?: string): QueueOrigin {
  return { key: `album:${platform}:${id}`, kind: "album", title: name?.trim() || "专辑" };
}

export const RECENT_ORIGIN: QueueOrigin = { key: "recent", kind: "recent", title: "最近播放" };
/** 我的 → 本地音乐. */
export const LOCAL_ORIGIN: QueueOrigin = { key: "local", kind: "library", title: "本地音乐" };

/** The in-app assistant's conversation. */
export function sessionOrigin(id: string, title?: string): QueueOrigin {
  return { key: `session:${id || "new"}`, kind: "session", title: title?.trim() || "助手" };
}

/** An agent outside the app (MCP client, command line): one group per kind of source. */
export function externalOrigin(source: string): QueueOrigin {
  const title = source === "cli" ? "命令行" : "外部 agent";
  return { key: `agent:${source || "mcp"}`, kind: "session", title };
}

/** What a playlist/album page passes for a platform collection (`kind` is the page's `kind` query). */
export function collectionOrigin(kind: string, platform: string, id: string, name?: string): QueueOrigin {
  return kind === "album" ? albumOrigin(platform, id, name) : platformPlaylistOrigin(platform, id, name);
}
