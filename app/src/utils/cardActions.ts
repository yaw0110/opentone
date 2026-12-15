/**
 * What a click on a song card does (H1d). Pure: the stores come in as arguments, so the same code is
 * tested without a window. Every action returns what to tell the conversation (`text` for the model,
 * `data` for the card to draw its state from) or null when nothing happened. Nothing here goes through
 * the agent's approval: the user clicked, that is the approval. Rows written here belong to the user,
 * except on a card an outside agent presented (`by`): those rows carry mcp:<client> / cli (B1).
 */
import type { Song, WriteBy } from "../api";
import type { QueueOrigin } from "./queue";
import { playAll, saveAsPlaylist, type LibraryLike, type PlayerLike, type SuggestedAction } from "./showcase";

/** More than this many downloads at once ask first, the same line the assistant's download tool draws. */
export const DOWNLOAD_CONFIRM_OVER = 10;

export type CardActionKind = SuggestedAction["kind"];

export interface CardActionResult {
  /** What the model reads: 「用户在歌曲卡片上：…」. */
  text: string;
  /** What the card reads after a reload. */
  data: Record<string, unknown> & { action: CardActionKind };
}

export interface CardActionDeps {
  lib: LibraryLike & {
    loaded: boolean;
    init(): Promise<void>;
    find(id: string): { name: string } | undefined;
    /** Run library writes as `by` (the outside agent whose card this is); absent = the user. */
    as?: <T>(by: WriteBy | undefined, fn: () => T) => T;
  };
  player: PlayerLike & { appendToQueue(songs: Song[], origin?: QueueOrigin): unknown };
  downloads: { enqueue(song: Song): Promise<void> };
  confirm: (message: string) => Promise<boolean>;
  say: (message: string, kind?: "success" | "error" | "info") => void;
  /** Who the rows written by a click belong to: an outside agent's card writes mcp:<client> / cli. */
  by?: WriteBy;
}

const PREFIX = "用户在歌曲卡片上：";

/** The button's label for a suggested action. */
export function actionLabel(a: SuggestedAction): string {
  switch (a.kind) {
    case "save_playlist":
      return `存为歌单《${a.name ?? ""}》`;
    case "add_to_playlist":
      return `加入《${a.playlistName ?? "歌单"}》`;
    case "play":
      return "播放这些歌";
    case "queue":
      return "加入播放队列";
    case "download":
      return "下载这些歌";
  }
}

/** A stable id of one button on a card: the same kind of action to the same place is one button. */
export function actionKey(a: SuggestedAction): string {
  return `${a.kind}:${a.name ?? ""}:${a.playlistId ?? ""}`;
}

/** Run library writes as the outside caller when the card came from one; otherwise as the user. */
function withBy<T>(deps: CardActionDeps, fn: () => T): T {
  return deps.by && deps.lib.as ? deps.lib.as(deps.by, fn) : fn();
}

export async function runCardAction(
  a: SuggestedAction,
  songs: Song[],
  origin: QueueOrigin | undefined,
  deps: CardActionDeps,
): Promise<CardActionResult | null> {
  if (!songs.length) return null;
  const n = songs.length;
  switch (a.kind) {
    case "play": {
      if (!playAll(deps.player, songs, origin)) return null;
      return { text: `${PREFIX}播放全部（${n} 首）`, data: { action: "play", count: n } };
    }
    case "queue": {
      await deps.player.appendToQueue(songs, origin);
      return { text: `${PREFIX}加入播放队列（${n} 首）`, data: { action: "queue", count: n } };
    }
    case "save_playlist": {
      if (!deps.lib.loaded) await deps.lib.init();
      const res = withBy(deps, () => saveAsPlaylist(deps.lib, a.name ?? "", songs));
      if (!res) {
        deps.say("没能存为歌单", "error");
        return null;
      }
      deps.say(`已存为歌单「${res.name}」（${res.added} 首）`, "success");
      return {
        text: `${PREFIX}存为歌单《${res.name}》（${res.added} 首）`,
        data: { action: "save_playlist", playlistId: res.id, name: res.name, added: res.added, count: n },
      };
    }
    case "add_to_playlist": {
      if (!deps.lib.loaded) await deps.lib.init();
      const target = a.playlistId ? deps.lib.find(a.playlistId) : undefined;
      if (!a.playlistId || !target) {
        deps.say("这个歌单已经不存在了", "error");
        return null;
      }
      const pid = a.playlistId;
      let added = 0;
      withBy(deps, () => {
        for (const s of songs) if (deps.lib.addSong(pid, s, { quiet: true })) added++;
      });
      const had = n - added;
      deps.say(added ? `已加入「${target.name}」（${added} 首${had ? `，${had} 首已有` : ""}）` : `「${target.name}」里已经有这些歌了`, added ? "success" : "info");
      return {
        text: `${PREFIX}加入歌单《${target.name}》（新增 ${added} 首${had ? `，${had} 首本来就在` : ""}）`,
        data: { action: "add_to_playlist", playlistId: a.playlistId, name: target.name, added, count: n },
      };
    }
    case "download": {
      if (n > DOWNLOAD_CONFIRM_OVER && !(await deps.confirm(`下载这 ${n} 首歌？`))) return null;
      for (const s of songs) await deps.downloads.enqueue(s);
      return { text: `${PREFIX}下载（${n} 首）`, data: { action: "download", count: n } };
    }
  }
}
