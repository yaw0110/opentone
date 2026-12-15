/** ndjson lines and the chat transcript they fold into. Pure: the store does I/O. */

export interface AgentError {
  code: string;
  message: string;
  hint?: string;
}

export interface AgentUsage {
  prompt_tokens?: number;
  completion_tokens?: number;
  total_tokens?: number;
  cached?: number;
  cache_write?: number;
  cacheReported?: boolean;
}

/** One failed try of a model request that was retried (D-40): its error code and how long it waited. */
export interface AgentAttempt {
  code: string;
  delayMs: number;
}

export interface AgentEvent {
  type: string;
  usage?: AgentUsage;
  durationMs?: number;
  delta?: string;
  id?: string;
  name?: string;
  arguments?: unknown;
  risk?: string;
  summary?: string;
  ok?: boolean;
  result?: unknown;
  error?: AgentError;
  code?: string;
  message?: string;
  hint?: string;
  /** On done: a non-fatal problem during the turn, e.g. compaction could not finish. */
  notice?: string;
  /** On retry (D-40): which retry this is (1-based) and how long it waits first. */
  attempt?: number;
  delayMs?: number;
  /** On done and error (H1c): completed | limit | truncated | cancelled | failed. */
  reason?: string;
  /** On user: the queued message handed to the model. On a terminal event with next: the message the next turn starts with. */
  text?: string;
  /** On a terminal event: input queued during the turn started the session's next turn; follow it. */
  next?: boolean;
}

export interface UIMessage {
  seq?: number;
  role: string;
  compaction?: boolean;
  text?: string;
  toolCalls?: { id: string; name: string; arguments: unknown }[];
  id?: string;
  name?: string;
  arguments?: unknown;
  ok?: boolean;
  result?: unknown;
  error?: AgentError;
  approval?: string;
  cancelled?: boolean;
  failed?: AgentError;
  durationMs?: number;
  usage?: AgentUsage;
  /** user: sent during a turn (not the message that started it). */
  queued?: boolean;
  /** assistant: why the turn ended when it did not simply finish (limit, truncated). */
  reason?: string;
  /** assistant: failed tries of the model request before this reply came (H1e). */
  attempts?: AgentAttempt[];
}

export interface UserItem {
  kind: "user";
  key: string;
  text: string;
  /** Sent during a turn and handed to the model in the middle of it; it did not start the turn. */
  queued?: boolean;
}
export interface AssistantItem {
  kind: "assistant";
  key: string;
  text: string;
  failed?: AgentError;
  cancelled?: boolean;
  usage?: AgentUsage;
}
export interface ToolItem {
  kind: "tool";
  key: string;
  name: string;
  arguments: unknown;
  phase: "running" | "approval" | "done";
  risk?: string;
  summary?: string;
  ok?: boolean;
  result?: unknown;
  error?: AgentError;
  cancelled?: boolean;
  /** Wall time of the call (approval wait included). From the sidecar, or measured while streaming. */
  durationMs?: number;
  /** Client clock when the call was first seen running; only for live timing. */
  startedAt?: number;
  /** Token usage of the model round that issued this tool call. */
  roundUsage?: AgentUsage;
}
export interface ErrorItem {
  kind: "error";
  key: string;
  error: AgentError;
}
/** End of a turn: carries the turn's token usage when the model reported it. */
export interface EndItem {
  kind: "end";
  key: string;
  usage?: AgentUsage;
  /** limit or truncated: the turn stopped short and offers 「继续」. */
  reason?: string;
  /** Model requests of this turn that were tried again before they went through (H1e). */
  attempts?: AgentAttempt[];
}
export interface CompactionItem {
  kind: "compaction";
  key: string;
}
export type ChatItem = UserItem | AssistantItem | ToolItem | ErrorItem | EndItem | CompactionItem;

/** Tool name → the verb on a 「正在 …」 card. One table. */
export const TOOL_ACTIONS: Record<string, string> = {
  search_songs: "搜索歌曲",
  find_songs: "查找歌曲",
  list_platforms: "查看平台",
  list_toplists: "查看榜单",
  get_toplist_songs: "读取榜单",
  search_playlists: "搜索歌单",
  get_playlist_songs: "读取歌单",
  search_albums: "搜索专辑",
  get_album_songs: "读取专辑",
  get_lyrics: "获取歌词",
  list_my_playlists: "查看我的歌单",
  get_my_playlist: "读取我的歌单",
  get_recent_plays: "查看最近播放",
  list_downloads: "查看下载",
  create_playlist: "新建歌单",
  add_to_playlist: "加入歌单",
  remove_from_playlist: "移出歌单",
  reorder_playlist: "重排歌单",
  rename_playlist: "重命名歌单",
  delete_playlist: "删除歌单",
  play: "播放歌曲",
  playback_control: "控制播放",
  get_now_playing: "查看正在播放",
  download_songs: "下载歌曲",
  retry_download: "重试下载",
  show_songs: "展示歌曲",
  list_sessions: "查找往期会话",
  read_session: "阅读往期会话",
  list_plugins: "查看音源插件",
  inspect_plugin: "检查音源插件",
  install_plugin: "安装音源插件",
  set_plugin_enabled: "启停音源插件",
  uninstall_plugin: "卸载音源插件",
};

export function toolAction(name: string): string {
  return TOOL_ACTIONS[name] ?? name;
}

export function riskLabel(risk?: string): string {
  if (risk === "destructive") return "删除";
  if (risk === "download") return "下载";
  if (risk === "write") return "修改";
  return "";
}

export function needsModelSettings(code?: string): boolean {
  return code === "model_not_configured";
}

export function readAgentFailure(body: string, fallback = "出错了"): AgentError {
  try {
    const j = JSON.parse(body) as { error?: AgentError };
    if (j.error?.message) return { code: j.error.code ?? "", message: j.error.message, hint: j.error.hint ?? "" };
  } catch {
    /* not the agent error shape */
  }
  const text = body.trim();
  return { code: "", message: text || fallback };
}

/** Split a byte stream's text into JSON values. A line may arrive in pieces; blank lines are ignored. */
export function createLineParser() {
  let buf = "";
  function take(final: boolean): unknown[] {
    const lines = buf.split("\n");
    buf = final ? "" : (lines.pop() ?? "");
    const out: unknown[] = [];
    for (const line of lines) {
      const s = line.trim();
      if (!s) continue;
      try {
        out.push(JSON.parse(s));
      } catch {
        /* a complete line that is not JSON is dropped */
      }
    }
    return out;
  }
  return {
    push(chunk: string) {
      buf += chunk;
      return take(false);
    },
    flush() {
      if (!buf) return [] as unknown[];
      if (!buf.endsWith("\n")) buf += "\n";
      return take(true);
    },
  };
}

function clone<T>(v: T): T {
  return JSON.parse(JSON.stringify(v)) as T;
}

export function messagesToItems(messages: UIMessage[]): ChatItem[] {
  const items: ChatItem[] = [];
  const tools = new Map<string, ToolItem>();
  let attempts: AgentAttempt[] = []; // of the turn so far; they surface on its end item
  messages.forEach((m, i) => {
    const n = m.seq ?? i;
    if (m.role === "compaction" || m.compaction) {
      items.push({ kind: "compaction", key: `c${n}` });
      return;
    }
    if (m.role === "user") {
      if (!m.queued) attempts = [];
      items.push({ kind: "user", key: `u${n}`, text: m.text ?? "", ...(m.queued ? { queued: true } : {}) });
      return;
    }
    if (m.role === "assistant") {
      let roundUsage = m.usage;
      if (m.attempts?.length) attempts = [...attempts, ...m.attempts];
      const hasTools = (m.toolCalls?.length ?? 0) > 0;
      if (m.text) {
        items.push({
          kind: "assistant",
          key: `a${n}`,
          text: m.text,
          ...(m.failed ? { failed: m.failed } : {}),
          ...(m.cancelled ? { cancelled: true } : {}),
        });
      } else if (m.failed) {
        items.push({ kind: "error", key: `e${n}`, error: m.failed });
      }
      for (const c of m.toolCalls ?? []) {
        const card: ToolItem = {
          kind: "tool",
          key: c.id,
          name: c.name,
          arguments: c.arguments,
          phase: "running",
          ...(roundUsage ? { roundUsage } : {}),
        };
        if (roundUsage) roundUsage = undefined;
        tools.set(c.id, card);
        items.push(card);
      }
      // A round with tool calls carries its usage on its first step; the final round's goes on the turn's end item
      // (one place each, so session and turn totals never count a round twice).
      if ((m.usage || m.reason || attempts.length) && !hasTools) {
        items.push({
          kind: "end",
          key: `end${n}`,
          ...(m.usage ? { usage: m.usage } : {}),
          ...(m.reason ? { reason: m.reason } : {}),
          ...(attempts.length ? { attempts } : {}),
        });
        attempts = [];
      }
      return;
    }
    if (m.role === "tool" && m.id) {
      let card = tools.get(m.id);
      if (!card) {
        card = { kind: "tool", key: m.id, name: m.name ?? "", arguments: m.arguments, phase: "done" };
        tools.set(m.id, card);
        items.push(card);
      }
      card.phase = "done";
      card.name = m.name || card.name;
      if (m.arguments !== undefined) card.arguments = m.arguments;
      card.ok = m.ok;
      card.result = m.result;
      card.error = m.error;
      card.cancelled = m.cancelled;
      if (m.durationMs !== undefined) card.durationMs = m.durationMs;
    }
  });
  return items;
}

/**
 * Drop everything after the message that started the running turn: that part replays from events.
 * A message sent during the turn (queued) does not start it, and its event comes back with the replay.
 */
export function dropTurnTail(items: ChatItem[]): ChatItem[] {
  let i = items.length - 1;
  while (i >= 0 && !(items[i]?.kind === "user" && !(items[i] as UserItem).queued)) i--;
  if (i < 0) return [];
  return items.slice(0, i + 1).map((it) => clone(it));
}

export interface TurnState {
  items: ChatItem[];
  running: boolean;
  error?: AgentError;
  /** The turn ended and the session's next turn already started with this queued text (H1c). */
  next?: string;
}

/**
 * Folds one turn's events onto a transcript, incrementally. Items the new events do not touch
 * keep their object identity, so a long conversation re-renders only the rows that changed.
 * `prefix` keeps the keys of this turn's text segments unique across turns.
 */
export function createTurnReducer(base: ChatItem[], prefix = "t", now: () => number = Date.now) {
  const items: ChatItem[] = base.map((it) => clone(it));
  const pos = new Map<string, number>();
  items.forEach((it, i) => {
    if (it.kind === "tool") pos.set(it.key, i);
  });
  let textOpen = false;
  let seg = 0;
  let running = true;
  let error: AgentError | undefined;
  let next: string | undefined;
  const attempts: AgentAttempt[] = []; // model requests this turn that were retried (retry events)

  function tool(id: string, name: string | undefined, change: (card: ToolItem) => void) {
    let i = pos.get(id);
    let card: ToolItem;
    if (i === undefined) {
      card = { kind: "tool", key: id, name: name ?? "", arguments: undefined, phase: "running", startedAt: now() };
      i = items.length;
      items.push(card);
      pos.set(id, i);
    } else {
      card = { ...(items[i] as ToolItem) };
      if (name) card.name = name;
    }
    change(card);
    items[i] = card;
  }

  function apply(ev: AgentEvent) {
    if (ev.type === "text") {
      if (!ev.delta) return;
      const last = items[items.length - 1];
      if (!textOpen || last?.kind !== "assistant") {
        seg++;
        items.push({ kind: "assistant", key: `${prefix}-seg-${seg}`, text: ev.delta });
        textOpen = true;
        return;
      }
      items[items.length - 1] = { ...last, text: last.text + ev.delta };
      return;
    }
    textOpen = false;
    if (ev.type === "user") {
      // A message sent during the turn reached the model: its 「待发送」 bar becomes a bubble here.
      items.push({ kind: "user", key: `${prefix}-user-${items.length}`, text: ev.text ?? "", queued: true });
      return;
    }
    if (ev.type === "compaction") {
      items.push({ kind: "compaction", key: `${prefix}-compaction-${items.length}` });
      return;
    }
    if (ev.type === "retry") {
      attempts.push({ code: ev.code ?? "", delayMs: ev.delayMs ?? 0 });
      return;
    }
    if (ev.type === "tool_call" && ev.id) {
      tool(ev.id, ev.name, (card) => {
        if (card.phase !== "running") return;
        card.name = ev.name || card.name;
        card.arguments = ev.arguments;
        card.startedAt ??= now();
      });
      return;
    }
    if (ev.type === "approval" && ev.id) {
      tool(ev.id, ev.name, (card) => {
        if (card.phase === "done") return;
        card.phase = "approval";
        card.risk = ev.risk;
        card.summary = ev.summary;
        if (ev.arguments !== undefined) card.arguments = ev.arguments;
      });
      return;
    }
    if (ev.type === "tool_result" && ev.id) {
      tool(ev.id, ev.name, (card) => {
        card.phase = "done";
        card.ok = ev.ok;
        card.result = ev.result;
        card.error = ev.error;
        if (typeof ev.durationMs === "number") card.durationMs = ev.durationMs;
        else if (card.startedAt !== undefined && card.durationMs === undefined) card.durationMs = Math.max(0, now() - card.startedAt);
      });
      return;
    }
    if (ev.type === "done") {
      running = false;
      if (ev.next) next = ev.text ?? "";
      items.push({
        kind: "end",
        key: `${prefix}-end`,
        ...(ev.usage ? { usage: ev.usage } : {}),
        ...(ev.reason === "limit" || ev.reason === "truncated" ? { reason: ev.reason } : {}),
        ...(attempts.length ? { attempts: attempts.slice() } : {}),
      });
      return;
    }
    if (ev.type === "error") {
      running = false;
      if (ev.next) next = ev.text ?? "";
      error = { code: ev.code ?? "", message: ev.message ?? "出错了", hint: ev.hint ?? "" };
      items.push({ kind: "error", key: `${prefix}-err`, error });
    }
  }

  return {
    push(events: AgentEvent[]): TurnState {
      for (const ev of events) apply(ev);
      return { items: items.slice(), running, ...(error ? { error } : {}), ...(next !== undefined ? { next } : {}) };
    },
  };
}

export function applyEvents(base: ChatItem[], events: AgentEvent[]): TurnState {
  return createTurnReducer(base).push(events);
}

const SONG_LIST = new Set([
  "search_songs",
  "get_toplist_songs",
  "get_playlist_songs",
  "get_album_songs",
  "get_my_playlist",
  "get_recent_plays",
  "get_now_playing",
]);

export function isSongTool(name: string): boolean {
  return SONG_LIST.has(name);
}

function refOf(v: unknown): string {
  if (!v || typeof v !== "object") return "";
  const ref = (v as { song_ref?: unknown }).song_ref;
  return typeof ref === "string" ? ref : "";
}

/** song_ref values to resolve. Search keeps the first version of each group. */
export function songRefsOf(name: string, result: unknown): string[] {
  if (!result || typeof result !== "object") return [];
  const r = result as Record<string, unknown>;
  if (name === "search_songs" && Array.isArray(r.songs)) {
    const refs: string[] = [];
    for (const g of r.songs) {
      if (!g || typeof g !== "object") continue;
      const versions = (g as { versions?: unknown }).versions;
      const ref = refOf(Array.isArray(versions) ? versions[0] : undefined);
      if (ref) refs.push(ref);
    }
    return refs;
  }
  if (name === "get_recent_plays" && Array.isArray(r.plays)) {
    return r.plays
      .map((p) => refOf(p && typeof p === "object" ? (p as { song?: unknown }).song : undefined))
      .filter((s) => s !== "");
  }
  if (name === "get_now_playing") {
    const refs: string[] = [];
    const cur = refOf(r.song);
    if (cur) refs.push(cur);
    if (Array.isArray(r.queue)) {
      for (const s of r.queue) {
        const ref = refOf(s);
        if (ref && !refs.includes(ref)) refs.push(ref);
      }
    }
    return refs;
  }
  if (SONG_LIST.has(name) && Array.isArray(r.songs)) return r.songs.map(refOf).filter((s) => s !== "");
  return [];
}

function n(v: unknown): number {
  return typeof v === "number" ? v : 0;
}
function s(v: unknown): string {
  return typeof v === "string" ? v : "";
}

/** 「读了《夜跑歌单》第 3–42 条」: what read_session's interface result says (title, first, last). */
export function sessionReadText(r: Record<string, unknown>): string {
  const title = s(r.title) ? `《${s(r.title)}》` : "往期会话";
  const first = n(r.first);
  const last = n(r.last);
  return n(r.count) > 0 && last >= first ? `读了${title}第 ${first}–${last} 条` : `读了${title}`;
}

/** One line for a tool that did not return songs. Lyrics also come back in full. */
export function resultLine(name: string, result: unknown): { text: string; lyrics?: string } {
  const r = result && typeof result === "object" ? (result as Record<string, unknown>) : {};
  switch (name) {
    case "get_lyrics": {
      const text = s(r.text);
      if (!text) return { text: s(r.note) || "没有歌词" };
      const first = text.split("\n").find((l) => l.trim()) ?? "歌词";
      return { text: first, lyrics: text };
    }
    case "create_playlist":
      return { text: `已创建歌单「${s(r.name)}」（${n(r.added)} 首）` };
    case "add_to_playlist":
      return { text: `已添加 ${n(r.added)} 首${n(r.skipped) ? `，跳过 ${n(r.skipped)} 首已有` : ""}` };
    case "remove_from_playlist":
      return { text: `已移除 ${n(r.removed)} 首` };
    case "reorder_playlist":
      return { text: `已重排，共 ${n(r.count)} 首` };
    case "rename_playlist":
      return { text: `已改名为「${s(r.name)}」` };
    case "delete_playlist":
      return { text: "已删除歌单" };
    case "play": {
      const now = r.now_playing && typeof r.now_playing === "object" ? s((r.now_playing as { name?: unknown }).name) : "";
      if (now) return { text: `正在播放「${now}」` };
      if (r.mode === "next") return { text: "已插到下一首" };
      if (r.mode === "append") return { text: "已加到播放队列" };
      return { text: "已开始播放" };
    }
    case "playback_control":
      return { text: r.state === "paused" ? "已暂停" : "已继续播放" };
    case "download_songs": {
      const results = Array.isArray(r.results) ? r.results : [];
      const queued = results.filter((x) => x && typeof x === "object" && ((x as { status?: string }).status === "queued" || (x as { status?: string }).status === "exists")).length;
      return { text: `下载：${queued} 首已在队列（共 ${results.length} 首）` };
    }
    case "retry_download":
      return { text: "已重新加入下载" };
    case "find_songs": {
      const rows = Array.isArray(r.results) ? r.results : [];
      return { text: `找到 ${n(r.found)}/${rows.length} 首` };
    }
    case "list_platforms":
      return { text: `已启用 ${Array.isArray(r.platforms) ? r.platforms.length : 0} 个平台` };
    case "list_toplists":
      return { text: `${s(r.name) || "榜单"}：${Array.isArray(r.toplists) ? r.toplists.length : 0} 张` };
    case "search_playlists":
      return { text: `找到 ${Array.isArray(r.playlists) ? r.playlists.length : 0} 个歌单` };
    case "search_albums":
      return { text: `找到 ${Array.isArray(r.albums) ? r.albums.length : 0} 张专辑` };
    case "list_my_playlists":
      return { text: `我的歌单 ${Array.isArray(r.playlists) ? r.playlists.length : 0} 张` };
    case "list_downloads":
      return { text: `下载记录 ${Array.isArray(r.downloads) ? r.downloads.length : 0} 条` };
    case "list_sessions":
      return { text: `往期会话 ${Array.isArray(r.sessions) ? r.sessions.length : 0} 个` };
    case "read_session":
      return { text: sessionReadText(r) };
    case "list_plugins":
      return { text: `音源插件 ${Array.isArray(r.plugins) ? r.plugins.length : 0} 个` };
    case "inspect_plugin":
      return { text: `检查了音源插件「${s(r.name) || s(r.id)}」` };
    case "install_plugin": {
      const p = r.installed && typeof r.installed === "object" ? (r.installed as Record<string, unknown>) : {};
      return { text: `已安装音源插件「${s(p.name) || s(p.id)}」` };
    }
    case "set_plugin_enabled": {
      const p = r.plugin && typeof r.plugin === "object" ? (r.plugin as Record<string, unknown>) : {};
      return { text: p.enabled === true ? "已启用音源插件" : "已停用音源插件" };
    }
    case "uninstall_plugin":
      return { text: s(r.message) || "已卸载音源插件" };
    default:
      return { text: s(r.note) || "已完成" };
  }
}
