/** How tool calls show in the conversation: status, one-line summary, grouping into steps. Pure. */
import type { AgentAttempt, AgentUsage, AssistantItem, ChatItem, EndItem, ErrorItem, ToolItem, UserItem } from "./agentStream";

export type StepStatus = "running" | "approval" | "ok" | "error" | "rejected" | "cancelled";

export function stepStatus(t: ToolItem): StepStatus {
  if (t.phase === "running") return "running";
  if (t.phase === "approval") return "approval";
  if (t.cancelled || t.error?.code === "cancelled") return "cancelled";
  if (t.ok) return "ok";
  if (t.error?.code === "rejected") return "rejected";
  return "error";
}

export const STATUS_LABEL: Record<StepStatus, string> = {
  running: "进行中",
  approval: "等待确认",
  ok: "完成",
  error: "失败",
  rejected: "已拒绝",
  cancelled: "已取消",
};

function obj(v: unknown): Record<string, unknown> {
  return v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : {};
}
function str(v: unknown): string {
  return typeof v === "string" ? v.trim() : "";
}
function count(v: unknown): number {
  return Array.isArray(v) ? v.length : 0;
}

const PLAY_MODE: Record<string, string> = { now: "立即播放", next: "下一首播放", append: "加到队列末尾" };
const CONTROL: Record<string, string> = { pause: "暂停", resume: "继续", next: "下一首", previous: "上一首" };
const DL_STATUS: Record<string, string> = { queued: "排队中", running: "下载中", done: "已完成", error: "失败" };

/**
 * The key arguments of a call, as the text after the action name: `搜索歌曲 · 「晴天 周杰伦」`.
 * `label` turns a platform id into its name; the result fills in names the arguments only hold ids for.
 */
export function stepSummary(name: string, args: unknown, result?: unknown, label: (id: string) => string = (s) => s): string {
  const a = obj(args);
  const r = obj(result);
  const plat = str(a.platform) ? label(str(a.platform)) : "";
  const join = (...parts: string[]) => parts.filter(Boolean).join(" · ");
  switch (name) {
    case "search_songs":
    case "search_playlists":
    case "search_albums":
      return join(str(a.query) ? `「${str(a.query)}」` : "", plat);
    case "list_toplists":
      return plat || (str(r.platform) ? label(str(r.platform)) : "");
    case "get_toplist_songs":
    case "get_playlist_songs":
    case "get_album_songs": {
      const where = plat || (str(r.platform) ? label(str(r.platform)) : "");
      const name = str(r.name);
      return join(name && name !== where ? `「${name}」` : "", where);
    }
    case "get_my_playlist":
      return str(r.name) ? `「${str(r.name)}」` : "";
    case "show_songs":
      return str(a.title) ? `「${str(a.title)}」` : count(a.song_refs) ? `${count(a.song_refs)} 首` : "";
    case "create_playlist":
      return join(str(a.name) ? `「${str(a.name)}」` : "", count(a.song_refs) ? `${count(a.song_refs)} 首` : "");
    case "add_to_playlist":
    case "remove_from_playlist":
    case "download_songs":
      return count(a.song_refs) ? `${count(a.song_refs)} 首` : "";
    case "rename_playlist":
      return str(a.name) ? `改为「${str(a.name)}」` : "";
    case "play":
      return join(count(a.song_refs) ? `${count(a.song_refs)} 首` : "", PLAY_MODE[str(a.mode)] ?? "");
    case "playback_control":
      return CONTROL[str(a.action)] ?? "";
    case "list_downloads":
      return DL_STATUS[str(a.status)] ?? "";
    case "get_recent_plays":
      return typeof a.limit === "number" ? `${a.limit} 条` : "";
    case "list_sessions":
      return str(a.query) ? `「${str(a.query)}」` : "";
    case "read_session":
      return str(r.title) ? `《${str(r.title)}》` : "";
    default:
      return "";
  }
}

/** 0.4 秒 / 12.3 秒 / 1 分 5 秒. */
export function fmtElapsed(ms?: number): string {
  if (ms === undefined || !Number.isFinite(ms) || ms < 0) return "";
  if (ms < 100) return "<0.1 秒";
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} 秒`;
  const s = Math.round(ms / 1000);
  return `${Math.floor(s / 60)} 分 ${s % 60} 秒`;
}

export function fmtUsage(u?: AgentUsage): string {
  if (!u) return "";
  const total = u.total_tokens ?? (u.prompt_tokens ?? 0) + (u.completion_tokens ?? 0);
  if (!total) return "";
  const n = total >= 10_000 ? `${(total / 1000).toFixed(1)}k` : total.toLocaleString("en-US");
  return `${n} tokens`;
}

export interface SessionUsageStats {
  prompt: number;
  completion: number;
  total: number;
  cached: number;
  turns: number;
  cacheReported: boolean;
}

function mergeUsage(into: SessionUsageStats, u: AgentUsage) {
  into.prompt += u.prompt_tokens ?? 0;
  into.completion += u.completion_tokens ?? 0;
  into.cached += u.cached ?? 0;
  const part = (u.prompt_tokens ?? 0) + (u.completion_tokens ?? 0);
  into.total += u.total_tokens ?? (part > 0 ? part : 0);
  if (u.cacheReported) into.cacheReported = true;
}

/** Session token totals: sum per-request usage and legacy turn-end items. */
export function sessionUsage(items: ChatItem[]): SessionUsageStats | null {
  const stats: SessionUsageStats = { prompt: 0, completion: 0, total: 0, cached: 0, turns: 0, cacheReported: false };
  let turnHas = false;
  for (const it of items) {
    if (it.kind === "user") {
      if (it.queued) continue; // sent during a turn: the same turn goes on
      if (turnHas) stats.turns++;
      turnHas = false;
      continue;
    }
    if (it.kind === "end" && it.usage) {
      mergeUsage(stats, it.usage);
      turnHas = true;
    } else if (it.kind === "assistant" && it.usage) {
      mergeUsage(stats, it.usage);
      turnHas = true;
    } else if (it.kind === "tool" && it.roundUsage) {
      mergeUsage(stats, it.roundUsage);
      turnHas = true;
    }
  }
  if (turnHas) stats.turns++;
  if (stats.turns === 0 && stats.total === 0 && !stats.cacheReported) return null;
  return stats;
}

/** Title bar: 「输入 N（缓存命中 x%）· 输出 M」or「缓存未报告」. */
export function fmtSessionUsageLine(u: SessionUsageStats): string {
  const n = (v: number) => v.toLocaleString("en-US");
  const inp = n(u.prompt);
  const out = n(u.completion);
  if (!u.cacheReported) {
    return `输入 ${inp}（缓存未报告）· 输出 ${out}`;
  }
  const pct = u.prompt > 0 ? Math.round((u.cached / u.prompt) * 100) : 0;
  return `输入 ${inp}（缓存命中 ${pct}%）· 输出 ${out}`;
}

const ATTEMPT_WHY: Record<string, string> = {
  model_server: "模型服务出错",
  model_rate_limited: "请求太频繁",
  model_unreachable: "连不上模型服务",
  model_bad_response: "回复中途断开",
};

/** One failed try of a model request, for the footer's expandable list: 「第 1 次：模型服务出错，等了 2.0 秒再试」. */
export function fmtAttempt(a: AgentAttempt, index: number): string {
  const why = ATTEMPT_WHY[a.code] ?? (a.code ? `出错（${a.code}）` : "出错");
  const wait = fmtElapsed(a.delayMs);
  return `第 ${index + 1} 次：${why}${wait ? `，等了 ${wait}再试` : ""}`;
}

/** 「重试过 2 次」. */
export function fmtRetries(attempts: AgentAttempt[]): string {
  return `重试过 ${attempts.length} 次`;
}

/** One model round inside a step (quiet). */
export function fmtRoundUsage(u?: AgentUsage): string {
  if (!u) return "";
  const inp = u.prompt_tokens ?? 0;
  if (!inp && !u.completion_tokens) return "";
  if (!u.cacheReported) {
    return `输入 ${inp.toLocaleString("en-US")}（缓存未报告）`;
  }
  const pct = inp > 0 ? Math.round(((u.cached ?? 0) / inp) * 100) : 0;
  return `输入 ${inp.toLocaleString("en-US")}（命中 ${pct}%）`;
}

function addUsage(acc: AgentUsage | undefined, u: AgentUsage): AgentUsage {
  const part = (u.prompt_tokens ?? 0) + (u.completion_tokens ?? 0);
  const addTotal = u.total_tokens ?? (part > 0 ? part : 0);
  const out: AgentUsage = {
    prompt_tokens: (acc?.prompt_tokens ?? 0) + (u.prompt_tokens ?? 0),
    completion_tokens: (acc?.completion_tokens ?? 0) + (u.completion_tokens ?? 0),
    cached: (acc?.cached ?? 0) + (u.cached ?? 0),
    cache_write: (acc?.cache_write ?? 0) + (u.cache_write ?? 0),
    cacheReported: !!(acc?.cacheReported || u.cacheReported),
    total_tokens: (acc?.total_tokens ?? 0) + addTotal,
  };
  return out;
}

/** The tool whose result is a card in the reply, not a step. */
export const SHOW_SONGS = "show_songs";

export type Block =
  | { kind: "user"; key: string; item: UserItem }
  | { kind: "assistant"; key: string; item: AssistantItem; streaming: boolean }
  | { kind: "error"; key: string; item: ErrorItem }
  | { kind: "steps"; key: string; steps: ToolItem[] }
  /** show_songs: a song-list card in the reply itself, never folded into a step group. */
  | { kind: "songs"; key: string; step: ToolItem }
  | { kind: "footer"; key: string; steps: number; usage?: AgentUsage; attempts?: AgentAttempt[] }
  /** The turn stopped short (step limit used up, or the reply was cut off): says so and offers 「继续」 (H1c). */
  | { kind: "stopped"; key: string; reason: "limit" | "truncated" }
  /**
   * Calls past one of the turn's step limits: never run, so one quiet line per reason (「已用满 8 轮」,
   * 「一轮最多 12 个调用」 …) instead of N red 「失败」 steps.
   */
  | { kind: "skipped"; key: string; count: number; reason: string }
  | { kind: "compaction"; key: string };

/** The runtime's code for a call it did not run because the turn hit its step limit. */
export const STEP_LIMIT = "step_limit";
export function isStepLimited(t: ToolItem): boolean {
  return t.phase === "done" && t.error?.code === STEP_LIMIT;
}
/**
 * The reason of a skipped call: the runtime's short message (「已用满 8 轮」). Sessions stored before D2
 * have one long sentence (「步数已到上限，本轮不能再调用工具。…」): keep its first clause.
 */
export function skipReason(t: ToolItem): string {
  return (t.error?.message ?? "").split(/[，。,]/)[0]!.trim() || "步数已到上限";
}
export function skippedText(n: number, reason = "步数已到上限"): string {
  return `${reason}，后面的 ${n} 次调用没有执行`;
}

/**
 * Transcript → what the thread draws. Consecutive tool calls (no text between them) become one
 * step group; show_songs breaks out as its own card and is not counted as a step. Every finished
 * turn gets a footer with its step count and usage. The turn still running has no footer yet.
 * Calls cut off by the step limit are neither steps nor counted: they become one `skipped` line
 * after their group.
 */
export function buildBlocks(items: ChatItem[], running: boolean): Block[] {
  const out: Block[] = [];
  let group: ToolItem[] | null = null;
  let turnKey = "";
  let steps = 0;
  let usage: AgentUsage | undefined;
  let attempts: AgentAttempt[] = [];
  let ended = false;
  let endReason: "limit" | "truncated" | "" = "";
  let skipped: ToolItem[] = [];

  function closeGroup() {
    if (group?.length) out.push({ kind: "steps", key: `g-${group[0]!.key}`, steps: group });
    group = null;
    const byReason = new Map<string, ToolItem[]>();
    for (const s of skipped) {
      const r = skipReason(s);
      byReason.set(r, [...(byReason.get(r) ?? []), s]);
    }
    for (const [reason, list] of byReason) out.push({ kind: "skipped", key: `s-${list[0]!.key}`, count: list.length, reason });
    skipped = [];
  }
  function closeTurn(final: boolean) {
    closeGroup();
    if (!turnKey) return;
    const live = final && running && !ended;
    if (!live && endReason) out.push({ kind: "stopped", key: `x-${turnKey}`, reason: endReason });
    if (!live && (steps > 0 || usage || attempts.length)) {
      out.push({ kind: "footer", key: `f-${turnKey}`, steps, ...(usage ? { usage } : {}), ...(attempts.length ? { attempts } : {}) });
    }
  }

  items.forEach((it, i) => {
    if (it.kind === "compaction") {
      closeGroup();
      out.push({ kind: "compaction", key: it.key });
      return;
    }
    if (it.kind === "user") {
      if (it.queued) {
        // Sent while the turn ran: a bubble in the middle of it, not a new turn (no footer, counters go on).
        closeGroup();
        out.push({ kind: "user", key: it.key, item: it });
        return;
      }
      closeTurn(false);
      turnKey = it.key;
      steps = 0;
      usage = undefined;
      attempts = [];
      ended = false;
      endReason = "";
      out.push({ kind: "user", key: it.key, item: it });
      return;
    }
    if (it.kind === "tool" && it.name === SHOW_SONGS) {
      closeGroup();
      out.push({ kind: "songs", key: `c-${it.key}`, step: it });
      return;
    }
    if (it.kind === "tool" && isStepLimited(it)) {
      skipped.push(it);
      return;
    }
    if (it.kind === "tool") {
      steps++;
      if (it.roundUsage) usage = addUsage(usage, it.roundUsage);
      (group ??= []).push(it);
      return;
    }
    if (it.kind === "end") {
      if ((it as EndItem).usage) usage = addUsage(usage, (it as EndItem).usage!);
      if ((it as EndItem).attempts?.length) attempts = [...attempts, ...(it as EndItem).attempts!];
      const why = (it as EndItem).reason;
      endReason = why === "limit" || why === "truncated" ? why : "";
      ended = true;
      return;
    }
    closeGroup();
    if (it.kind === "assistant") {
      if (it.usage) usage = addUsage(usage, it.usage);
      out.push({ kind: "assistant", key: it.key, item: it, streaming: running && i === items.length - 1 });
      return;
    }
    out.push({ kind: "error", key: it.key, item: it });
  });
  closeTurn(true);
  return out;
}

/**
 * The key of the `stopped` note that offers 「继续」: only the last turn's, and only when nothing follows it
 * but its footer. "" when there is none.
 */
export function continueBlockKey(blocks: Block[]): string {
  for (let i = blocks.length - 1; i >= 0; i--) {
    const b = blocks[i]!;
    if (b.kind === "footer") continue;
    return b.kind === "stopped" ? b.key : "";
  }
  return "";
}

/** Collapsed unless something in it still needs the user or is still running. */
export function groupOpenByDefault(steps: ToolItem[]): boolean {
  return steps.some((s) => s.phase !== "done");
}

/** A group waiting for the user says so, not 「正在执行」; cancelled steps count as not done (F14). */
export function groupTitle(steps: ToolItem[]): string {
  const done = steps.filter((s) => s.phase === "done").length;
  const failed = steps.filter((s) => {
    const st = stepStatus(s);
    return st === "error" || st === "rejected" || st === "cancelled";
  }).length;
  if (steps.some((s) => s.phase === "approval")) return `等待确认 · ${done}/${steps.length} 步`;
  if (done < steps.length) return `正在执行 · ${done}/${steps.length} 步`;
  return failed ? `执行了 ${steps.length} 步，${failed} 步未完成` : `执行了 ${steps.length} 步`;
}

/** The thinking placeholder shows while the model is between outputs. */
export function isThinking(items: ChatItem[], running: boolean): boolean {
  if (!running) return false;
  const last = items[items.length - 1];
  if (!last || last.kind === "user") return true;
  return last.kind === "tool" && last.phase === "done";
}
