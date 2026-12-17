import { defineStore } from "pinia";
import { computed, ref } from "vue";
import {
  ApiError,
  answerAgentApproval,
  cancelAgentTurn,
  createAgentSession,
  deleteAgentSession,
  exportAgentSession,
  getAgentConfig,
  getAgentSession,
  listAgentSessions,
  listTools,
  openAgentNdjson,
  postAgentNote,
  putAgentConfig,
  renameAgentSession,
  saveAgentSessionExport,
  toolSongs,
  withdrawAgentQueued,
  type AgentNote,
  type AgentSession,
  type Song,
  type ToolListing,
} from "../api";
import type { ApprovalMode } from "../utils/agentConfigForm";
import {
  createLineParser,
  createTurnReducer,
  dropTurnTail,
  isSongTool,
  messagesToItems,
  readAgentFailure,
  songRefsOf,
  type AgentError,
  type AgentEvent,
  type ChatItem,
  type ToolItem,
  type UIMessage,
} from "../utils/agentStream";
import { downloadTextFile, pickSavePath } from "../platform";
import { echoTab, echoTarget } from "../utils/echo";
import { REF_TOOLS } from "../utils/resultView";
import { toast } from "./toast";
import { useUiStore } from "./ui";
import { useWorkspaceStore } from "./workspace";

/** Tools the chat itself echoes. Playlist and playback tools are echoed by the window executor. */
const CHAT_ECHO = new Set(["download_songs", "retry_download", "get_toplist_songs", "list_toplists"]);

/** song_refs to resolve for a step, or null when it has nothing (yet). */
export function refsToShow(it: ToolItem): string[] | null {
  if (REF_TOOLS.has(it.name)) {
    const a = it.arguments;
    if (!a || typeof a !== "object") return null;
    const list = (a as { song_refs?: unknown }).song_refs;
    return Array.isArray(list) ? list.filter((r): r is string => typeof r === "string" && r !== "") : [];
  }
  if (it.phase !== "done" || it.ok !== true || !isSongTool(it.name)) return null;
  return songRefsOf(it.name, it.result);
}

/** turnError.code of a running turn the window lost track of (F7): the card offers a reload. */
export const CODE_DISCONNECTED = "disconnected";

function downloadText(result: unknown): string {
  const rows = result && typeof result === "object" ? (result as { results?: unknown }).results : undefined;
  const n = Array.isArray(rows) ? rows.length : 0;
  return n ? `把 ${n} 首加入下载` : "加入了下载";
}

export const useChatStore = defineStore("chat", () => {
  const sessions = ref<AgentSession[]>([]);
  const sessionsLoaded = ref(false);
  const currentId = ref("");
  const items = ref<ChatItem[]>([]);
  const running = ref(false);
  /** Opening a session (between the click and its messages). */
  const loading = ref(false);
  const configured = ref<boolean | null>(null);
  const model = ref("");
  const approval = ref<ApprovalMode>("auto");
  const tools = ref<ToolListing[]>([]);
  const turnError = ref<AgentError | null>(null);
  const contextWindow = ref(0);
  const lastPromptTokens = ref(0);
  /** The last send never reached the sidecar; its text went back to the box, so there is nothing to retry (F8). */
  const unsent = ref(false);
  /** Input sent during the running turn that the model has not seen yet (H1c): one text, lines joined. */
  const queuedText = ref("");
  /**
   * Input that was waiting when the user stopped the turn: stop does not send it, the sidecar gives it back
   * and the input box takes it (Composer watches this, appends it to the draft and clears it).
   */
  const returnedText = ref("");
  const songs = ref<Record<string, (Song | null)[]>>({});
  /**
   * What the user did in the interface in this conversation (H1d): card clicks and undos, as the sidecar keeps
   * them. A card's 「已存为歌单」 and the like are read from here, so they survive a reload.
   */
  const notes = ref<AgentNote[]>([]);
  const awaiting = computed(() => items.value.some((it) => it.kind === "tool" && it.phase === "approval"));
  const lastUserText = computed(() => {
    for (let i = items.value.length - 1; i >= 0; i--) {
      const it = items.value[i];
      if (it?.kind === "user") return it.text;
    }
    return "";
  });

  let gen = 0;
  let reading: AbortController | null = null;
  const inflight = new Set<string>();
  /** Tool results already echoed to the workspace (or present before the stream started). */
  const echoed = new Set<string>();

  function stopRead() {
    reading?.abort();
    reading = null;
  }

  /**
   * Tell the conversation what the user just did (a click on a card, an undo): the sidecar stores it as a hidden
   * message the model reads with the history, and it works while a turn runs. The change itself is already
   * made, so a failure only costs the model knowing: say so, and keep the note here so the card still shows it.
   */
  async function recordNote(sessionId: string, note: Pick<AgentNote, "kind" | "text" | "ref" | "data">) {
    if (!sessionId) return;
    if (sessionId === currentId.value) notes.value = [...notes.value, note];
    try {
      await postAgentNote(sessionId, note);
    } catch {
      toast("没能把这一步告诉助手，它之后可能不知道", { kind: "warn" });
    }
  }

  /** The latest click of `action` on a card (by the call id of its show_songs step), if any. */
  function cardNote(stepKey: string, action: string, match?: (data: Record<string, unknown>) => boolean): AgentNote | null {
    for (let i = notes.value.length - 1; i >= 0; i--) {
      const n = notes.value[i]!;
      if (n.kind !== "card_action" || n.ref !== stepKey || n.data?.action !== action) continue;
      if (!match || match(n.data)) return n;
    }
    return null;
  }

  /** The playlist a card was saved as, when it was. */
  function savedPlaylistOf(stepKey: string): { id: string; name: string } | null {
    const d = cardNote(stepKey, "save_playlist")?.data;
    return d && typeof d.playlistId === "string" && d.playlistId ? { id: d.playlistId, name: typeof d.name === "string" ? d.name : "歌单" } : null;
  }

  async function refreshConfig() {
    try {
      const cfg = await getAgentConfig();
      configured.value = !!(cfg.baseURL && cfg.model);
      model.value = cfg.model;
      if (cfg.approval === "readonly" || cfg.approval === "ask" || cfg.approval === "auto") approval.value = cfg.approval;
    } catch {
      if (configured.value === null) configured.value = false;
    }
  }

  async function setApproval(next: ApprovalMode) {
    const prev = approval.value;
    if (prev === next) return;
    approval.value = next;
    try {
      await putAgentConfig({ approval: next });
    } catch (e) {
      approval.value = prev;
      throw e;
    }
  }

  async function loadTools() {
    try {
      tools.value = (await listTools("app")).tools ?? [];
    } catch {
      /* the panel shows its own empty state */
    }
  }

  async function refreshSessions() {
    const res = await listAgentSessions();
    sessions.value = res.sessions ?? [];
    sessionsLoaded.value = true;
  }

  /**
   * The songs a step shows, keyed by the step: a lookup's result songs, or the songs a write
   * (建歌单、播放、下载…) was given, so its row and approval card can name them.
   */
  async function hydrate(g: number) {
    for (const it of items.value) {
      if (it.kind !== "tool") continue;
      const refs = refsToShow(it);
      if (!refs) continue;
      if (songs.value[it.key] || inflight.has(it.key)) continue;
      if (!refs.length) {
        songs.value = { ...songs.value, [it.key]: [] };
        continue;
      }
      inflight.add(it.key);
      const key = it.key;
      try {
        const res = await toolSongs(refs);
        if (g !== gen) return;
        songs.value = { ...songs.value, [key]: res.songs ?? [] };
      } catch {
        if (g === gen) songs.value = { ...songs.value, [key]: [] };
      } finally {
        inflight.delete(key);
      }
    }
  }

  function markSeen(list: ChatItem[]) {
    for (const it of list) if (it.kind === "tool" && it.phase === "done") echoed.add(it.key);
  }

  /** Echo results the chat owns (downloads, charts) the first time they arrive live. */
  function echoNew(list: ChatItem[]) {
    const ws = useWorkspaceStore();
    for (const it of list) {
      if (it.kind !== "tool" || it.phase !== "done" || echoed.has(it.key)) continue;
      echoed.add(it.key);
      const t = it as ToolItem;
      if (!t.ok || !CHAT_ECHO.has(t.name) || !echoTab(t.name)) continue;
      const text = t.name === "download_songs" ? downloadText(t.result) : t.name === "retry_download" ? "重新下载了 1 首" : undefined;
      ws.echo({ tool: t.name, source: "app", ...(text ? { text } : {}), target: echoTarget(t.name, t.arguments, t.result) });
    }
  }

  /**
   * Reads one turn's events. `hop` counts the turns chained after the first one of this send (H1c): it keeps
   * the keys of each turn's items apart.
   */
  async function readBody(res: Response, g: number, id: string, base: ChatItem[], signal: AbortSignal, hop = 0) {
    const reader = res.body?.getReader();
    if (!reader) return;
    const dec = new TextDecoder();
    const parser = createLineParser();
    const turn = createTurnReducer(base, hop ? `g${g}.${hop}` : `g${g}`);
    /** Set when the turn ended and queued input started the session's next turn. */
    let chained: string | undefined;
    try {
      while (!signal.aborted) {
        const { done, value } = await reader.read();
        const rows = parser.push(value ? dec.decode(value, { stream: !done }) : "");
        if (done) rows.push(...parser.flush());
        if (rows.length && g === gen && currentId.value === id) {
          const next = turn.push(rows as AgentEvent[]);
          // A non-fatal problem in the turn (e.g. compaction could not finish): say it once, quietly.
          for (const e of rows as AgentEvent[]) {
            if (e.type === "done" && e.notice) toast(e.notice, { kind: "warn" });
            // The model request failed in passing and is tried again (D-40): say so, it waits a few seconds.
            if (e.type === "retry" && e.message) toast(e.message, { kind: "warn", ms: Math.max(2000, (e.delayMs ?? 0) + 1000) });
            // The queued message reached the model: its bar turns into a bubble (the reducer added it).
            if (e.type === "user" && e.text === queuedText.value) queuedText.value = "";
            // Stopped with input waiting: it is not sent; it goes back to the input box.
            if (e.type === "error" && e.reason === "cancelled" && e.text && !e.next) {
              queuedText.value = "";
              returnedText.value = returnedText.value ? `${returnedText.value}\n${e.text}` : e.text;
            }
          }
          if (next.next !== undefined) chained = next.next;
          items.value = next.items;
          running.value = next.running || chained !== undefined;
          // A stream error is already an item. turnError is only for failures that never become one.
          if (!next.error) turnError.value = null;
          echoNew(next.items);
          void hydrate(g);
        }
        if (done) break;
        if ((rows as AgentEvent[]).some((e) => e.type === "done" || e.type === "error")) break;
      }
    } finally {
      reader.releaseLock();
    }
    if (chained !== undefined && g === gen && currentId.value === id && !signal.aborted) {
      // The sidecar started the next turn with what was queued: show it as the user's message and follow it.
      const user: ChatItem = { kind: "user", key: `chain-${g}.${hop + 1}-${items.value.length}`, text: chained };
      if (queuedText.value === chained) queuedText.value = "";
      items.value = [...items.value, user];
      running.value = true;
      void refreshSessions().catch(() => {});
      await follow(g, id, items.value, hop + 1);
      return;
    }
    if (g === gen) {
      running.value = false;
      void refreshSessions().catch(() => {});
      void refreshContext(g, id);
    }
  }

  /** After a turn: the window and the latest prompt size (「上下文 x%」) come from the saved session. */
  async function refreshContext(g: number, id: string) {
    try {
      const detail = await getAgentSession(id);
      if (g !== gen || currentId.value !== id) return;
      contextWindow.value = detail.contextWindow ?? 0;
      lastPromptTokens.value = detail.lastPromptTokens ?? 0;
    } catch {
      /* keep the last known values */
    }
  }

  async function follow(g: number, id: string, base: ChatItem[], hop = 0) {
    const ctrl = new AbortController();
    reading = ctrl;
    try {
      const res = await openAgentNdjson(`/api/agent/sessions/${encodeURIComponent(id)}/events`, { signal: ctrl.signal });
      if (g !== gen) {
        await res.body?.cancel();
        return;
      }
      await readBody(res, g, id, base, ctrl.signal, hop);
    } catch (err) {
      if (g !== gen || ctrl.signal.aborted) return;
      if (err instanceof ApiError && err.status === 404) {
        try {
          const detail = await getAgentSession(id);
          if (g !== gen) return;
          items.value = messagesToItems((detail.messages ?? []) as UIMessage[]);
          markSeen(items.value);
          running.value = false;
          void hydrate(g);
        } catch {
          /* leave the seeded cards */
        }
        return;
      }
      // The turn may still run on the sidecar, but this window no longer follows
      // it: stop showing 「生成中」 and offer to reload the session (F7).
      running.value = false;
      turnError.value = { code: CODE_DISCONNECTED, message: "连接中断，点此重新载入", hint: "助手可能仍在处理，重新载入可以接上" };
    }
  }

  /** Reopen the current session from the sidecar (after a lost connection). */
  async function reload() {
    const id = currentId.value;
    if (!id) return;
    turnError.value = null;
    try {
      await open(id);
    } catch {
      if (!currentId.value) currentId.value = id;
      turnError.value = { code: CODE_DISCONNECTED, message: "连接中断，点此重新载入", hint: "还是连不上，稍后再试" };
    }
  }

  function reset() {
    gen++;
    stopRead();
    currentId.value = "";
    items.value = [];
    songs.value = {};
    running.value = false;
    turnError.value = null;
    unsent.value = false;
    queuedText.value = "";
    echoed.clear();
    notes.value = [];
  }

  async function open(id: string) {
    const g = ++gen;
    stopRead();
    currentId.value = id;
    notes.value = [];
    turnError.value = null;
    unsent.value = false;
    queuedText.value = "";
    songs.value = {};
    echoed.clear();
    loading.value = true;
    useUiStore().rememberSession(id);
    try {
      const detail = await getAgentSession(id);
      if (g !== gen) return;
      contextWindow.value = detail.contextWindow ?? 0;
      lastPromptTokens.value = detail.lastPromptTokens ?? 0;
      notes.value = detail.notes ?? [];
      const saved = messagesToItems((detail.messages ?? []) as UIMessage[]);
      markSeen(saved);
      if (detail.running) {
        const base = dropTurnTail(saved);
        const pending = (detail.pending ?? []) as AgentEvent[];
        items.value = createTurnReducer(base, `g${g}`).push(pending).items;
        running.value = true;
        queuedText.value = detail.queued ?? "";
        void follow(g, id, base);
        return;
      }
      items.value = saved;
      running.value = false;
      void hydrate(g);
    } catch (e) {
      if (g === gen) reset();
      throw e;
    } finally {
      if (g === gen) loading.value = false;
    }
  }

  /** After a reload: reopen the session the user was in. */
  async function restore() {
    if (currentId.value) return;
    const id = useUiStore().lastSession;
    if (!id) return;
    try {
      await open(id);
    } catch {
      useUiStore().rememberSession("");
    }
  }

  /**
   * Sends a message. False when it never reached the sidecar (the session could
   * not be created, or the POST was refused): the optimistic bubble is taken
   * back and the caller puts the text back in the box (F8).
   */
  async function send(text: string): Promise<boolean> {
    const body = text.trim();
    if (!body) return false;
    // A turn is running: the message waits for the assistant's next step (H1c).
    if (running.value) return queueInput(body);
    const g = ++gen;
    stopRead();
    // Optimistic: the message and the thinking placeholder show before the session even exists.
    const user: ChatItem = { kind: "user", key: `local-${g}`, text: body };
    items.value = [...items.value, user];
    running.value = true;
    turnError.value = null;
    unsent.value = false;
    const takeBack = (err: unknown) => {
      items.value = items.value.filter((it) => it.key !== user.key);
      running.value = false;
      unsent.value = true;
      turnError.value = err instanceof ApiError ? readAgentFailure(err.body) : { code: "", message: "发送失败" };
      return false;
    };
    let id = currentId.value;
    try {
      if (!id) {
        const created = await createAgentSession();
        id = created.id;
        if (g !== gen) return true;
        currentId.value = id;
        useUiStore().rememberSession(id);
        void refreshSessions().catch(() => {});
      }
    } catch (err) {
      if (g !== gen) return true;
      return takeBack(err);
    }
    const base = items.value;
    const ctrl = new AbortController();
    reading = ctrl;
    let res: Response;
    try {
      res = await openAgentNdjson(`/api/agent/sessions/${encodeURIComponent(id)}/messages`, {
        method: "POST",
        body: JSON.stringify({ text: body }),
        signal: ctrl.signal,
      });
    } catch (err) {
      if (g !== gen || ctrl.signal.aborted) return true;
      return takeBack(err);
    }
    // From here the sidecar has the message; a broken stream is not a lost message.
    try {
      if (g !== gen) {
        await res.body?.cancel();
        return true;
      }
      await readBody(res, g, id, base, ctrl.signal);
    } catch {
      if (g !== gen || ctrl.signal.aborted) return true;
      running.value = false;
      turnError.value = { code: CODE_DISCONNECTED, message: "连接中断，点此重新载入", hint: "消息已发出，重新载入可以看到回答" };
    }
    return true;
  }

  /**
   * Sends a message into the running turn. The sidecar answers 202 with everything now waiting (this text
   * and any earlier one); the bar above the input shows it until the model takes it. False when it was refused.
   */
  async function queueInput(body: string): Promise<boolean> {
    const id = currentId.value;
    if (!id) return false;
    try {
      const res = await openAgentNdjson(`/api/agent/sessions/${encodeURIComponent(id)}/messages`, {
        method: "POST",
        body: JSON.stringify({ text: body }),
      });
      if (res.status === 202) {
        const j = (await res.json().catch(() => ({}))) as { text?: string };
        if (currentId.value === id) queuedText.value = j.text || body;
        return true;
      }
      // The turn had just ended, so this message started the next one: follow it from its first event.
      await res.body?.cancel();
      const g = ++gen;
      stopRead();
      items.value = [...items.value, { kind: "user", key: `local-${g}`, text: body }];
      running.value = true;
      turnError.value = null;
      queuedText.value = "";
      void follow(g, id, items.value);
      return true;
    } catch (err) {
      toast(err instanceof ApiError ? readAgentFailure(err.body).message : "发送失败", { kind: "error" });
      return false;
    }
  }

  /** Take the queued input back. Returns the text for the input box ("" when the model already has it). */
  async function withdraw(): Promise<string> {
    const id = currentId.value;
    if (!id || !queuedText.value) return "";
    try {
      const res = await withdrawAgentQueued(id);
      queuedText.value = "";
      return res.text ?? "";
    } catch (err) {
      // 404: the turn is over, nothing is waiting any more.
      if (err instanceof ApiError && err.status === 404) {
        queuedText.value = "";
        return "";
      }
      toast("没能撤回", { kind: "error" });
      return "";
    }
  }

  /** Send the last message again (after an error). */
  async function retry() {
    const text = lastUserText.value;
    if (!text || running.value) return;
    turnError.value = null;
    await send(text);
  }

  async function cancel() {
    const id = currentId.value;
    if (!id || !running.value) return;
    await cancelAgentTurn(id);
  }

  async function approve(callId: string, allow: boolean) {
    const id = currentId.value;
    if (!id) return;
    await answerAgentApproval(id, callId, allow);
  }

  /** A blank conversation; the session is created on the first message. */
  function startNew() {
    reset();
    useUiStore().rememberSession("");
  }

  async function create() {
    const created = await createAgentSession();
    await refreshSessions();
    await open(created.id);
  }

  async function rename(id: string, title: string) {
    const next = title.trim();
    if (!next) return;
    const saved = await renameAgentSession(id, next);
    sessions.value = sessions.value.map((s) => (s.id === id ? { ...s, ...saved } : s));
  }

  /** Save the whole conversation as a .json file: the system save dialog in the app, a download in a browser. */
  async function exportSession(id: string) {
    const title = sessions.value.find((s) => s.id === id)?.title || "新对话";
    const name = `${title.replace(/[\\/:*?"<>|\n\r]+/g, " ").replace(/\s+/g, " ").trim().slice(0, 60) || "对话"}.json`;
    try {
      const path = await pickSavePath(name, "json");
      if (path === null) return;
      if (typeof path === "string") {
        await saveAgentSessionExport(id, path);
        toast(`已导出到 ${path}`, { kind: "success" });
        return;
      }
      downloadTextFile(name, JSON.stringify(await exportAgentSession(id), null, 2));
      toast("已导出", { kind: "success", ms: 2500 });
    } catch (e) {
      toast(e instanceof ApiError ? "没能导出，请稍后重试" : "导出失败", { kind: "error" });
    }
  }

  async function remove(id: string) {
    await deleteAgentSession(id);
    if (currentId.value === id) startNew();
    await refreshSessions();
  }

  return {
    sessions,
    sessionsLoaded,
    currentId,
    items,
    running,
    loading,
    configured,
    model,
    approval,
    tools,
    turnError,
    contextWindow,
    lastPromptTokens,
    unsent,
    queuedText,
    returnedText,
    songs,
    notes,
    recordNote,
    cardNote,
    savedPlaylistOf,
    awaiting,
    lastUserText,
    refreshConfig,
    setApproval,
    loadTools,
    refreshSessions,
    open,
    restore,
    send,
    withdraw,
    retry,
    cancel,
    approve,
    reload,
    startNew,
    create,
    rename,
    exportSession,
    remove,
  };
});
