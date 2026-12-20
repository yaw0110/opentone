import type { LocalStatus, PluginPreview, Song, WriteBy } from "../api";
import { askConfirm } from "../ui/confirmBar";
import { askPluginInstall } from "../ui/pluginInstall";
import { connectAgent } from "../utils/agentChannel";
import { normalizePlaylistSort, playlistSortLabel } from "../utils/playlistSort";
import type { QueueOrigin } from "../utils/queue";
import { externalOrigin, sessionOrigin } from "../utils/queueOrigin";
import { useChatStore } from "./chat";
import { DEFAULT_ID, useLibraryStore } from "./library";
import { useLocalStore } from "./local";
import { usePlayerStore } from "./player";
import { useFeedsStore } from "./feeds";
import { usePluginsStore } from "./plugins";
import { usePresentStore } from "./present";
import { toast } from "./toast";
import { useUiStore } from "./ui";
import { useWorkspaceStore, type EchoInput } from "./workspace";
import { who } from "../utils/echo";

const keyOf = (s: Song) => `${s.source}:${s.id}`;

function asSong(raw: unknown): Song {
  if (!raw || typeof raw !== "object") throw new Error("歌曲数据不完整");
  const s = raw as Song;
  const source = s.source || s.platform || "";
  if (!s.id || !source) throw new Error("歌曲数据不完整");
  return { ...s, source, platform: s.platform || source, artist: s.artist || "" };
}

function songList(args: Record<string, unknown>): Song[] {
  const raw = args.songs;
  if (raw == null) return [];
  if (!Array.isArray(raw)) throw new Error("歌曲数据不完整");
  return raw.map(asSong);
}

async function library() {
  const lib = useLibraryStore();
  if (!lib.loaded) await lib.init();
  if (!lib.loaded) throw new Error("歌单还没有加载");
  return lib;
}

function undoPlaylistMissing() {
  toast("歌单已不存在", { kind: "info" });
}

function undoPlaylistModified() {
  toast("歌单已被修改，未撤销", { kind: "info" });
}

/**
 * Show what an agent did. In Agent mode the workspace echoes it (and owns 撤销); the toast is
 * only for when the workspace cannot be seen, and in App mode it is the old toast unchanged.
 */
function report(e: EchoInput, message: string, view?: string, session?: string) {
  // An undo of what the in-app assistant did is the user's own act: tell that conversation (H1d), so the
  // model does not go on believing it. Only when something was really taken back, and never for an outside
  // agent (MCP / command line have no conversation here).
  if (e.undo && e.source === "app" && session) {
    const run = e.undo;
    const what = e.text;
    e = {
      ...e,
      undo: () => {
        const done = run();
        if (done === false) return false;
        void useChatStore().recordNote(session, { kind: "undo", text: what ? `用户撤销了：${what}` : "用户撤销了助手的上一个操作" });
        return done;
      },
    };
  }
  if (useWorkspaceStore().echo(e)) return;
  const agentMode = useUiStore().mode === "agent";
  const lib = useLibraryStore();
  type ViewAction = { label: string; run: () => void } | { label: string; to: { path: string; query: { id: string } }; onNavigate?: () => void };
  const actions: ViewAction[] = [];
  if (e.undo) actions.push({ label: "撤销", run: e.undo });
  if (view && agentMode) actions.push({ label: "查看", run: () => useWorkspaceStore().reveal(e.tool, { playlist_id: view }, {}) });
  else if (view)
    actions.push({
      label: "查看",
      to: { path: "/library", query: { id: view } },
      onNavigate: () => lib.armAppEcho(view, e.added ?? []),
    });
  toast(message, { kind: "success", ...(actions.length ? { actions } : {}) });
}

/** The queue group an agent's songs belong to: its conversation, or the outside client. */
function agentOrigin(source?: string, session?: string): QueueOrigin | undefined {
  if (!source) return undefined;
  if (source === "app" && session) {
    const title = useChatStore().sessions.find((s) => s.id === session)?.title;
    return sessionOrigin(session, title);
  }
  if (source === "app") return sessionOrigin("");
  return externalOrigin(source);
}

/**
 * Who the library rows an agent command writes are recorded for: the in-app assistant's session, or
 * the outside caller the sidecar named (`mcp:<client>` / `cli`). Nothing = the user.
 */
function writeBy(source?: string, session?: string, by?: string): WriteBy | undefined {
  if (source === "app" && session) return { session };
  if (source && source !== "app" && by) return { actor: by };
  return undefined;
}

async function exec(op: string, args: Record<string, unknown>, source?: string, session?: string, by?: string): Promise<unknown> {
  const wb = writeBy(source, session, by);
  switch (op) {
    case "playlist.create":
      return createPlaylist(args, source, wb);
    case "playlist.add":
      return changeSongs(args, "add", source, wb);
    case "playlist.remove":
      return changeSongs(args, "remove", source, wb);
    case "playlist.reorder":
      return changeSongs(args, "reorder", source, wb);
    case "playlist.rename":
      return renamePlaylist(args, source, wb);
    case "playlist.delete":
      return deletePlaylist(args, source, wb);
    case "player.play":
      return play(args, source, session);
    case "player.control":
      return control(args, source);
    case "player.state":
      return nowPlaying();
    case "songs.present": {
      // present_songs: only the window's present store — never a conversation.
      const songs = songList(args);
      if (!songs.length) throw new Error("请提供歌曲");
      const title = typeof args.title === "string" ? args.title : "";
      const note = typeof args.note === "string" ? args.note : "";
      // actions / builtins / actions_handle: the server already merged the model's suggestions with
      // the card's own buttons into one row (cardButtons); the card draws exactly what it is sent.
      return usePresentStore().show(
        {
          songs,
          ...(title ? { title } : {}),
          ...(note ? { note } : {}),
          ...(args.actions !== undefined ? { actions: args.actions } : {}),
          ...(args.builtins !== undefined ? { builtins: args.builtins } : {}),
          ...(typeof args.actions_handle === "string" ? { actions_handle: args.actions_handle } : {}),
          ...(args.play_button !== undefined ? { play_button: args.play_button } : {}),
        },
        source,
        by,
      );
    }
    case "download.confirm":
      return confirmDownload(args, source);
    case "plugin.install":
      return confirmPluginInstall(args, source);
    case "plugin.uninstall":
      return confirmPluginUninstall(args, source);
    default:
      throw new Error("未知指令");
  }
}

async function createPlaylist(args: Record<string, unknown>, source?: string, wb?: WriteBy) {
  const name = String(args.name ?? "").trim();
  if (!name) throw new Error("请填写歌单名");
  const songs = songList(args);
  const lib = await library();
  let added = 0;
  const keys: string[] = [];
  const p = lib.as(wb, () => {
    const made = lib.create(name);
    if (!made) return undefined;
    for (const song of songs) {
      if (lib.addSong(made.id, song, { quiet: true })) {
        added++;
        keys.push(keyOf(song));
      }
    }
    return made;
  });
  if (!p) throw new Error("请填写歌单名");
  const id = p.id;
  report(
    { tool: "create_playlist", source, text: `新建了歌单『${p.name}』（${added} 首）`, target: { playlistId: id }, added: keys, undo: () => lib.remove(id) },
    `${who(source)}：已创建歌单『${p.name}』（${added} 首）`,
    id,
    wb?.session,
  );
  return { id, name: p.name, added };
}

async function changeSongs(args: Record<string, unknown>, kind: "add" | "remove" | "reorder", source?: string, wb?: WriteBy) {
  const id = String(args.playlist_id ?? "");
  const songs = songList(args);
  const lib = await library();
  const p = lib.find(id);
  if (!p) throw new Error("没有这个歌单");
  const target = { playlistId: id };
  if (kind === "add") {
    let added = 0;
    let skipped = 0;
    const keys: string[] = [];
    lib.as(wb, () => {
      for (const song of songs) {
        if (lib.addSong(id, song, { quiet: true })) {
          added++;
          keys.push(keyOf(song));
        } else skipped++;
      }
    });
    const undo = () => {
      const cur = lib.find(id);
      if (!cur) {
        undoPlaylistMissing();
        return false;
      }
      for (const k of keys) {
        const hit = cur.songs.find((s) => keyOf(s) === k);
        if (hit) lib.removeSong(id, hit);
      }
    };
    const extra = skipped ? `（跳过 ${skipped} 首已有）` : "";
    const what = added ? `向『${p.name}』添加了 ${added} 首${extra}` : `『${p.name}』里已经有这${skipped > 1 ? "些" : "首"}歌了`;
    report(
      { tool: "add_to_playlist", source, text: what, target, added: keys, ...(added ? { undo } : {}) },
      `${who(source)}：已向『${p.name}』添加 ${added} 首${extra}`,
      id,
      wb?.session,
    );
    return { added, skipped };
  }
  if (kind === "remove") {
    // index = position in the list before this removal (not after earlier removals in the same call):
    // the workspace strikes rows back in at these positions, and undo re-inserts them in ascending order.
    const beforeSongs = [...p.songs];
    const gone: { song: Song; index: number }[] = [];
    lib.as(wb, () => {
      for (const song of songs) {
        const at = beforeSongs.findIndex((s) => keyOf(s) === keyOf(song));
        if (at < 0) continue;
        const n = p.songs.length;
        lib.removeSong(id, song);
        if (p.songs.length < n) gone.push({ song: beforeSongs[at]!, index: at });
      }
    });
    const removed = gone.length;
    const undo = () => {
      if (!lib.find(id)) {
        undoPlaylistMissing();
        return false;
      }
      const sorted = [...gone].sort((a, b) => a.index - b.index);
      for (const row of sorted) lib.insertSongAt(id, row.song, row.index);
    };
    report(
      { tool: "remove_from_playlist", source, text: `从『${p.name}』移除了 ${removed} 首`, target, removed: gone, undo },
      `${who(source)}：已从『${p.name}』移除 ${removed} 首`,
      id,
      wb?.session,
    );
    return { removed };
  }
  const beforeKeys = p.songs.map(keyOf);
  const used = new Set<string>();
  const front: Song[] = [];
  for (const song of songs) {
    const k = keyOf(song);
    if (used.has(k)) continue;
    const hit = p.songs.find((s) => keyOf(s) === k);
    if (!hit) continue;
    used.add(k);
    front.push(hit);
  }
  const rest = p.songs.filter((s) => !used.has(keyOf(s)));
  lib.as(wb, () => lib.setSongOrder(id, [...front, ...rest]));
  const undo = () => {
    if (!lib.find(id)) {
      undoPlaylistMissing();
      return false;
    }
    lib.restoreSongOrder(id, beforeKeys);
  };
  const sort = normalizePlaylistSort(p.sort);
  const sortNote = sort !== "default" ? `当前按${playlistSortLabel(sort)}显示，切回默认顺序可见` : undefined;
  report(
    { tool: "reorder_playlist", source, text: `重排了『${p.name}』`, target, added: front.map(keyOf), undo },
    `${who(source)}：已重排『${p.name}』`,
    id,
    wb?.session,
  );
  return { count: p.songs.length, ...(sortNote ? { note: sortNote } : {}) };
}

async function renamePlaylist(args: Record<string, unknown>, source?: string, wb?: WriteBy) {
  const id = String(args.playlist_id ?? "");
  const name = String(args.name ?? "").trim();
  if (!name) throw new Error("请填写歌单名");
  const lib = await library();
  const p = lib.find(id);
  if (!p) throw new Error("没有这个歌单");
  const oldName = p.name;
  lib.as(wb, () => lib.rename(id, name));
  const newName = p.name;
  const undo = () => {
    const cur = lib.find(id);
    if (!cur) {
      undoPlaylistMissing();
      return false;
    }
    if (cur.name !== newName) {
      undoPlaylistModified();
      return false;
    }
    lib.rename(id, oldName);
  };
  report(
    { tool: "rename_playlist", source, text: `把『${oldName}』改名为『${newName}』`, target: { playlistId: id }, undo },
    `${who(source)}：已将『${oldName}』改名为『${newName}』`,
    id,
    wb?.session,
  );
  return { name: newName };
}

async function deletePlaylist(args: Record<string, unknown>, source?: string, wb?: WriteBy) {
  const id = String(args.playlist_id ?? "");
  const lib = await library();
  const p = lib.find(id);
  if (!p) throw new Error("没有这个歌单");
  if (id === DEFAULT_ID) throw new Error("默认歌单不能删除");
  // confirmed: the user already approved this in the in-app agent's conversation
  // (sidecar sets it only for that source), so no second confirm bar.
  if (args.confirmed !== true) {
    const ok = await askConfirm(`删除歌单『${p.name}』？`, { confirm: "删除", cancel: "保留" }, 60_000);
    if (!ok) throw new Error("用户没有确认删除");
  }
  const index = lib.playlists.findIndex((x) => x.id === id);
  const snap = JSON.parse(JSON.stringify(p)) as typeof p;
  const deletedName = snap.name;
  lib.as(wb, () => lib.remove(id));
  // Undo puts it back as a new playlist at the same place (a deleted row is never revived).
  const undo = () => {
    // false = already put back (a deleted row is never revived twice): nothing was undone this time.
    return lib.restorePlaylist(snap, index);
  };
  report(
    { tool: "delete_playlist", source, text: `删除了歌单『${deletedName}』`, target: {}, undo },
    `${who(source)}：已删除歌单『${deletedName}』`,
    undefined,
    wb?.session,
  );
  return { deleted: true };
}

async function confirmDownload(args: Record<string, unknown>, source?: string) {
  const n = Number(args.count);
  if (!Number.isInteger(n) || n <= 0) throw new Error("请提供歌曲");
  const ask = source === "app" ? `助手：请求下载 ${n} 首歌` : `外部 agent 请求下载 ${n} 首歌`;
  const ok = await askConfirm(ask, { confirm: "下载", cancel: "取消" }, 60_000);
  if (!ok) throw new Error("用户没有确认下载");
  return { confirmed: true };
}

/** install_plugin: the same confirmation as a manual install; the sidecar installs after the ack. */
async function confirmPluginInstall(args: Record<string, unknown>, source?: string) {
  const pv = args.preview as PluginPreview | undefined;
  if (!pv || typeof pv !== "object" || !pv.stageId || !pv.id) throw new Error("缺少插件信息");
  const ok = await askPluginInstall(pv, { source, ms: 60_000 });
  if (!ok) throw new Error("用户没有确认安装");
  return { confirmed: true };
}

async function confirmPluginUninstall(args: Record<string, unknown>, source?: string) {
  const name = String(args.name ?? args.plugin_id ?? "").trim();
  if (!name) throw new Error("缺少插件");
  const who = source === "app" ? "助手" : "外部 agent";
  const ok = await askConfirm(`${who}请求卸载音源「${name}」？`, { confirm: "卸载", cancel: "保留" }, 60_000);
  if (!ok) throw new Error("用户没有确认卸载");
  return { confirmed: true };
}

/** start: the row a card click began at. Only mode now uses it; anything out of range is 0. */
function startIndex(raw: unknown, count: number): number {
  return typeof raw === "number" && Number.isInteger(raw) && raw >= 0 && raw < count ? raw : 0;
}

async function play(args: Record<string, unknown>, source?: string, session?: string) {
  const mode = args.mode;
  if (mode !== "now" && mode !== "next" && mode !== "append") throw new Error("mode 只能是 now、next 或 append");
  const songs = songList(args);
  if (!songs.length) throw new Error("请提供歌曲");
  const player = usePlayerStore();
  await player.queueSongs(songs, mode, agentOrigin(source, session), startIndex(args.start, songs.length));
  const queued = player.currentSong;
  const live = player.heard;
  let now: { name: string; artist: string; platform: string; note?: string } | undefined;
  if (mode === "now") {
    const song = live ?? queued;
    if (song) {
      const platform = song.platform || song.source;
      const blocked = player.autoplayBlocked;
      const trial = !blocked && !!(live && queued && keyOf(live) !== keyOf(queued));
      const note = blocked
        ? "窗口阻止了自动播放，请在 OpenTone 里点播放"
        : trial
          ? `播放的是 ${platform} 平台的试用版本`
          : undefined;
      now = { name: song.name, artist: song.artist, platform, ...(note ? { note } : {}) };
    }
  }
  const what =
    mode === "now" && now ? `播放『${now.name}』` : mode === "next" ? `把 ${songs.length} 首插到下一首` : `把 ${songs.length} 首加到播放队列`;
  const seen = useWorkspaceStore().echo({ tool: "play", source, text: what, queueKeys: songs.map(keyOf) });
  if (!seen && mode === "now" && now && !player.autoplayBlocked) toast(`${who(source)}：正在播放『${now.name}』`, { kind: "info" });
  return { mode, count: songs.length, ...(now ? { now_playing: now } : {}) };
}

const CONTROL_TEXT: Record<string, string> = { pause: "暂停了播放", resume: "继续播放", next: "切到下一首", previous: "切到上一首" };

function control(args: Record<string, unknown>, source?: string) {
  const player = usePlayerStore();
  const action = String(args.action ?? "");
  let state: string;
  if (action === "pause") {
    if (player.playing) player.togglePlay();
    state = "paused";
  } else if (action === "resume") {
    if (!player.playing && player.currentSong) player.togglePlay();
    state = player.currentSong ? "playing" : "paused";
  } else if (action === "next" || action === "previous") {
    player.skip(action === "next" ? 1 : -1);
    state = "playing";
  } else throw new Error("未知的播放操作");
  useWorkspaceStore().echo({ tool: "playback_control", source, text: CONTROL_TEXT[action] });
  return { state };
}

function nowPlaying() {
  const player = usePlayerStore();
  const song = player.currentSong;
  return {
    ...(song ? { song } : {}),
    playing: player.playing,
    position_sec: Math.floor(player.currentTime || 0),
    queue: player.q.songs.slice(0, 10),
    queue_total: player.q.songs.length,
  };
}

export async function runAgentOp(op: string, args: Record<string, unknown> = {}, source?: string, session?: string, by?: string) {
  try {
    return { ok: true as const, result: await exec(op, args, source, session, by) };
  } catch (e) {
    return { ok: false as const, error: e instanceof Error ? e.message : "操作失败" };
  }
}

let stopChannel: (() => void) | undefined;

export function startAgentChannel() {
  stopChannel?.();
  stopChannel = connectAgent((cmd) => runAgentOp(cmd.op, cmd.args, cmd.source, cmd.session, cmd.by), {
    // An install by the assistant, an external agent or another window: reload plugins and platforms.
    // A subscription (action "feed") changing also changes the subscription list.
    plugins: (d) => {
      void usePluginsStore().refresh().catch(() => {});
      if ((d as { action?: string } | null)?.action === "feed") void useFeedsStore().load().catch(() => {});
    },
    // A scan of the 本地音乐 library finished.
    local: (st) => useLocalStore().scanned(st as LocalStatus),
  });
}

export function stopAgentChannel() {
  stopChannel?.();
  stopChannel = undefined;
}
