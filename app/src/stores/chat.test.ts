import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, it, vi } from "vitest";

const state = new Map<string, unknown>();
vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  getState: vi.fn(async (k: string) => (state.has(k) ? state.get(k) : null)),
  putState: vi.fn(async (k: string, v: unknown) => void state.set(k, v)),
  getAgentSession: vi.fn(),
  toolSongs: vi.fn(async () => ({ ok: true, songs: [] })),
  openAgentNdjson: vi.fn(),
  createAgentSession: vi.fn(),
  listAgentSessions: vi.fn(async () => ({ sessions: [] })),
  withdrawAgentQueued: vi.fn(),
  postAgentNote: vi.fn(async () => ({ ok: true, note: {} })),
}));

import {
  ApiError,
  createAgentSession,
  getAgentSession,
  openAgentNdjson,
  postAgentNote,
  toolSongs,
  withdrawAgentQueued,
  type AgentNote,
} from "../api";
import { toasts } from "./toast";
import { buildBlocks, continueBlockKey } from "../utils/toolSteps";
import { CODE_DISCONNECTED, refsToShow, useChatStore } from "./chat";
import { useUiStore } from "./ui";

describe("chat session restore", () => {
  beforeEach(() => {
    state.clear();
    vi.mocked(getAgentSession).mockReset();
    setActivePinia(createPinia());
  });

  it("reopens the last session after a full reload", async () => {
    state.set("agent_last_session", "s1");
    vi.mocked(getAgentSession).mockResolvedValue({
      id: "s1",
      title: "晴天",
      createdAt: 1,
      updatedAt: 2,
      running: false,
      pending: [],
      messages: [
        { seq: 1, role: "user", text: "放晴天" },
        { seq: 2, role: "assistant", text: "好的", usage: { total_tokens: 30 } },
      ],
    });
    await useUiStore().init();
    const chat = useChatStore();
    await chat.restore();
    expect(chat.currentId).toBe("s1");
    expect(chat.items.map((i) => i.kind)).toEqual(["user", "assistant", "end"]);
  });

  it("forgets a session that no longer exists", async () => {
    state.set("agent_last_session", "gone");
    vi.mocked(getAgentSession).mockRejectedValue(new ApiError(404, '{"ok":false,"error":{"code":"not_found","message":"没有"}}'));
    const ui = useUiStore();
    await ui.init();
    const chat = useChatStore();
    await chat.restore();
    expect(chat.currentId).toBe("");
    expect(ui.lastSession).toBe("");
  });

  it("does nothing without a remembered session", async () => {
    await useUiStore().init();
    await useChatStore().restore();
    expect(getAgentSession).not.toHaveBeenCalled();
  });
});

describe("songs a step names", () => {
  beforeEach(() => {
    state.clear();
    vi.mocked(getAgentSession).mockReset();
    vi.mocked(toolSongs).mockReset();
    setActivePinia(createPinia());
  });

  it("resolves the songs a write was given, also while it waits for approval", () => {
    const base = { kind: "tool" as const, key: "k" };
    expect(refsToShow({ ...base, name: "create_playlist", arguments: { name: "x", song_refs: ["s_1", "s_2"] }, phase: "approval" })).toEqual(["s_1", "s_2"]);
    expect(refsToShow({ ...base, name: "play", arguments: undefined, phase: "running" })).toBeNull();
    expect(refsToShow({ ...base, name: "rename_playlist", arguments: { name: "x" }, phase: "done", ok: true })).toBeNull();
    expect(refsToShow({ ...base, name: "search_songs", arguments: {}, phase: "running" })).toBeNull();
    expect(refsToShow({ ...base, name: "show_songs", arguments: { song_refs: ["s_1"] }, phase: "done", ok: true })).toBeNull();
  });

  it("reopens a conversation with its song-list card and the songs of its writes", async () => {
    const qing = { id: "q1", name: "晴天", artist: "周杰伦", source: "qq" };
    vi.mocked(toolSongs).mockResolvedValue({ ok: true, songs: [qing] });
    vi.mocked(getAgentSession).mockResolvedValue({
      id: "s2",
      title: "推荐",
      createdAt: 1,
      updatedAt: 2,
      running: false,
      pending: [],
      messages: [
        { seq: 1, role: "user", text: "推荐并建歌单" },
        {
          seq: 2,
          role: "assistant",
          toolCalls: [
            { id: "c1", name: "show_songs", arguments: { song_refs: ["s_1"], title: "给你的" } },
            { id: "c2", name: "create_playlist", arguments: { name: "晴天", song_refs: ["s_1"] } },
          ],
        },
        { seq: 3, role: "tool", id: "c1", name: "show_songs", ok: true, result: { title: "给你的", songs: [qing] } },
        { seq: 4, role: "tool", id: "c2", name: "create_playlist", ok: true, approval: "approved", result: { id: "u9", name: "晴天", added: 1 } },
        { seq: 5, role: "assistant", text: "好了", usage: { total_tokens: 9 } },
      ],
    });
    const chat = useChatStore();
    await chat.open("s2");
    await vi.waitFor(() => expect(chat.songs.c2).toEqual([qing]));
    expect(toolSongs).toHaveBeenCalledWith(["s_1"]);
    // the card needs no lookup: it carries its songs
    expect(chat.songs.c1).toBeUndefined();
    const blocks = buildBlocks(chat.items, chat.running);
    expect(blocks.map((b) => b.kind)).toEqual(["user", "songs", "steps", "assistant", "footer"]);
  });
});

describe("lost connections and failed sends", () => {
  beforeEach(() => {
    state.clear();
    vi.mocked(getAgentSession).mockReset();
    vi.mocked(openAgentNdjson).mockReset();
    vi.mocked(createAgentSession).mockReset();
    setActivePinia(createPinia());
  });

  const runningSession = {
    id: "s1",
    title: "t",
    createdAt: 1,
    updatedAt: 2,
    running: true,
    pending: [],
    messages: [{ seq: 1, role: "user", text: "找歌" }],
  };

  it("F7: a running turn whose stream cannot be followed stops showing 生成中 and offers a reload", async () => {
    vi.mocked(getAgentSession).mockResolvedValue(runningSession);
    vi.mocked(openAgentNdjson).mockRejectedValue(new TypeError("Failed to fetch"));
    const chat = useChatStore();
    await chat.open("s1");
    await vi.waitFor(() => expect(chat.turnError?.code).toBe(CODE_DISCONNECTED));
    expect(chat.running).toBe(false);
    expect(chat.turnError?.message).toBe("连接中断，点此重新载入");

    vi.mocked(getAgentSession).mockResolvedValue({ ...runningSession, running: false, messages: [...runningSession.messages, { seq: 2, role: "assistant", text: "好了" }] });
    await chat.reload();
    expect(chat.turnError).toBeNull();
    expect(chat.items.map((i) => i.kind)).toEqual(["user", "assistant"]);
  });

  it("F8: a refused send takes its bubble back and reports false", async () => {
    vi.mocked(createAgentSession).mockResolvedValue({ id: "s9", title: "", createdAt: 1, updatedAt: 1 });
    vi.mocked(openAgentNdjson).mockRejectedValue(
      new ApiError(429, '{"ok":false,"error":{"code":"busy","message":"同时进行的对话太多，请稍后"}}'),
    );
    const chat = useChatStore();
    expect(await chat.send("下载晴天")).toBe(false);
    expect(chat.items).toEqual([]);
    expect(chat.running).toBe(false);
    expect(chat.unsent).toBe(true);
    expect(chat.turnError?.message).toBe("同时进行的对话太多，请稍后");
  });

  it("F8: a session that cannot be created is a failed send too", async () => {
    vi.mocked(createAgentSession).mockRejectedValue(new TypeError("Failed to fetch"));
    const chat = useChatStore();
    expect(await chat.send("hi")).toBe(false);
    expect(chat.items).toEqual([]);
  });
});

describe("H1c: input during a running turn", () => {
  const enc = new TextEncoder();
  const line = (o: unknown) => enc.encode(`${JSON.stringify(o)}\n`);
  const ndjson = (...evs: unknown[]) => new Response(evs.map((e) => JSON.stringify(e)).join("\n") + "\n");
  const accepted = (text: string) => new Response(JSON.stringify({ ok: true, queued: true, text }), { status: 202 });
  /** A turn stream the test feeds by hand. */
  function openStream() {
    let c!: ReadableStreamDefaultController<Uint8Array>;
    const res = new Response(new ReadableStream<Uint8Array>({ start: (ctrl) => void (c = ctrl) }));
    return { res, push: (...evs: unknown[]) => evs.forEach((e) => c.enqueue(line(e))), end: () => c.close() };
  }

  beforeEach(() => {
    state.clear();
    vi.mocked(getAgentSession).mockReset();
    vi.mocked(openAgentNdjson).mockReset();
    vi.mocked(createAgentSession).mockReset();
    vi.mocked(withdrawAgentQueued).mockReset();
    vi.mocked(createAgentSession).mockResolvedValue({ id: "s1", title: "", createdAt: 1, updatedAt: 1 });
    setActivePinia(createPinia());
  });

  it("a message sent while the turn runs waits as 待发送, then becomes a bubble when the assistant takes it", async () => {
    const turn = openStream();
    vi.mocked(openAgentNdjson).mockResolvedValueOnce(turn.res).mockResolvedValueOnce(accepted("只要现场版"));
    const chat = useChatStore();
    const first = chat.send("找晴天");
    await vi.waitFor(() => expect(openAgentNdjson).toHaveBeenCalledTimes(1));
    turn.push({ type: "text", delta: "好，" });
    await vi.waitFor(() => expect(chat.items.map((i) => i.kind)).toEqual(["user", "assistant"]));
    expect(chat.running).toBe(true);

    expect(await chat.send("只要现场版")).toBe(true);
    const [path, init] = vi.mocked(openAgentNdjson).mock.calls[1]!;
    expect(path).toBe("/api/agent/sessions/s1/messages");
    expect(JSON.parse(String(init?.body))).toEqual({ text: "只要现场版" });
    expect(chat.queuedText).toBe("只要现场版");
    // not a bubble yet, and the turn goes on
    expect(chat.items.map((i) => i.kind)).toEqual(["user", "assistant"]);
    expect(chat.running).toBe(true);

    turn.push({ type: "user", text: "只要现场版" }, { type: "text", delta: "好的" });
    await vi.waitFor(() => expect(chat.queuedText).toBe(""));
    expect(chat.items.map((i) => i.kind)).toEqual(["user", "assistant", "user", "assistant"]);
    expect(chat.items[2]).toMatchObject({ text: "只要现场版", queued: true });
    turn.push({ type: "done", reason: "completed" });
    turn.end();
    await first;
    expect(chat.running).toBe(false);
  });

  it("withdrawing takes the waiting text back and the model never gets it", async () => {
    const turn = openStream();
    vi.mocked(openAgentNdjson).mockResolvedValueOnce(turn.res).mockResolvedValueOnce(accepted("算了"));
    vi.mocked(withdrawAgentQueued).mockResolvedValue({ ok: true, text: "算了" });
    const chat = useChatStore();
    const first = chat.send("找晴天");
    await vi.waitFor(() => expect(openAgentNdjson).toHaveBeenCalledTimes(1));
    turn.push({ type: "text", delta: "好" });
    await vi.waitFor(() => expect(chat.running).toBe(true));
    await chat.send("算了");
    expect(chat.queuedText).toBe("算了");
    expect(await chat.withdraw()).toBe("算了");
    expect(withdrawAgentQueued).toHaveBeenCalledWith("s1");
    expect(chat.queuedText).toBe("");
    // the turn never saw it
    turn.push({ type: "done", reason: "completed" });
    turn.end();
    await first;
    expect(chat.items.filter((i) => i.kind === "user")).toHaveLength(1);
    // withdrawing with nothing waiting asks nobody
    expect(await chat.withdraw()).toBe("");
    expect(withdrawAgentQueued).toHaveBeenCalledTimes(1);
  });

  it("withdraw after the turn is over (404) just clears the bar", async () => {
    const turn = openStream();
    vi.mocked(openAgentNdjson).mockResolvedValueOnce(turn.res).mockResolvedValueOnce(accepted("晚了"));
    vi.mocked(withdrawAgentQueued).mockRejectedValue(new ApiError(404, '{"ok":false,"error":{"code":"no_turn","message":"没有"}}'));
    const chat = useChatStore();
    const first = chat.send("找");
    await vi.waitFor(() => expect(openAgentNdjson).toHaveBeenCalledTimes(1));
    turn.push({ type: "text", delta: "好" });
    await vi.waitFor(() => expect(chat.running).toBe(true));
    await chat.send("晚了");
    expect(await chat.withdraw()).toBe("");
    expect(chat.queuedText).toBe("");
    turn.push({ type: "done" });
    turn.end();
    await first;
  });

  it("a turn that ends with input waiting is followed into the next turn", async () => {
    vi.mocked(openAgentNdjson)
      .mockResolvedValueOnce(ndjson({ type: "text", delta: "答一" }, { type: "done", reason: "completed", next: true, text: "再来" }))
      .mockResolvedValueOnce(ndjson({ type: "text", delta: "答二" }, { type: "done", reason: "completed" }));
    const chat = useChatStore();
    await chat.send("问一");
    expect(vi.mocked(openAgentNdjson).mock.calls[1]![0]).toBe("/api/agent/sessions/s1/events");
    expect(chat.items.map((i) => i.kind)).toEqual(["user", "assistant", "end", "user", "assistant", "end"]);
    expect(chat.items[3]).toMatchObject({ kind: "user", text: "再来" });
    expect(new Set(chat.items.map((i) => i.key)).size).toBe(chat.items.length);
    expect(chat.running).toBe(false);
    expect(chat.queuedText).toBe("");
  });

  it("a stopped turn gives the waiting input back for the input box instead of chaining", async () => {
    const turn = openStream();
    vi.mocked(openAgentNdjson).mockResolvedValueOnce(turn.res).mockResolvedValueOnce(accepted("改听周杰伦"));
    const chat = useChatStore();
    const first = chat.send("找晴天");
    await vi.waitFor(() => expect(openAgentNdjson).toHaveBeenCalledTimes(1));
    turn.push({ type: "text", delta: "好" });
    await vi.waitFor(() => expect(chat.running).toBe(true));
    await chat.send("改听周杰伦");
    expect(chat.queuedText).toBe("改听周杰伦");

    turn.push({ type: "error", code: "cancelled", message: "已停止", reason: "cancelled", text: "改听周杰伦" });
    turn.end();
    await first;
    expect(chat.queuedText).toBe("");
    expect(chat.returnedText).toBe("改听周杰伦");
    expect(chat.running).toBe(false);
    // not followed into a new turn, and not shown as a sent message
    expect(openAgentNdjson).toHaveBeenCalledTimes(2);
    expect(chat.items.filter((i) => i.kind === "user")).toHaveLength(1);
  });

  it("a stop with nothing waiting returns nothing", async () => {
    vi.mocked(openAgentNdjson).mockResolvedValueOnce(ndjson({ type: "error", code: "cancelled", message: "已停止", reason: "cancelled" }));
    const chat = useChatStore();
    await chat.send("找晴天");
    expect(chat.returnedText).toBe("");
    expect(chat.running).toBe(false);
  });

  it("reopening a running session shows what is waiting", async () => {
    const turn = openStream();
    vi.mocked(openAgentNdjson).mockResolvedValueOnce(turn.res);
    vi.mocked(getAgentSession).mockResolvedValue({
      id: "s1",
      title: "t",
      createdAt: 1,
      updatedAt: 2,
      running: true,
      pending: [],
      queued: "等着的话",
      messages: [{ seq: 1, role: "user", text: "找歌" }],
    });
    const chat = useChatStore();
    await chat.open("s1");
    expect(chat.queuedText).toBe("等着的话");
    turn.push({ type: "done" });
    turn.end();
  });

  it("a turn that used up its steps offers 「继续」, and a click sends a visible 继续", async () => {
    vi.mocked(openAgentNdjson)
      .mockResolvedValueOnce(ndjson({ type: "text", delta: "先到这里" }, { type: "done", reason: "limit" }))
      .mockResolvedValueOnce(ndjson({ type: "text", delta: "接着" }, { type: "done", reason: "completed" }));
    const chat = useChatStore();
    await chat.send("一批歌");
    let blocks = buildBlocks(chat.items, chat.running);
    expect(blocks.map((b) => b.kind)).toEqual(["user", "assistant", "stopped"]);
    expect(continueBlockKey(blocks)).not.toBe("");

    await chat.send("继续"); // what the button does
    const [, init] = vi.mocked(openAgentNdjson).mock.calls[1]!;
    expect(JSON.parse(String(init?.body))).toEqual({ text: "继续" });
    expect(chat.items.filter((i) => i.kind === "user").map((i) => (i as { text: string }).text)).toEqual(["一批歌", "继续"]);
    blocks = buildBlocks(chat.items, chat.running);
    expect(continueBlockKey(blocks)).toBe("");
  });
});

describe("H1d: what the user did on a card is told to the conversation", () => {
  const detail = (notes: AgentNote[]) => ({
    id: "s1",
    title: "夜跑",
    createdAt: 1,
    updatedAt: 2,
    running: false,
    pending: [],
    messages: [{ seq: 1, role: "user", text: "夜跑的歌" }],
    notes,
  });
  const saved = { kind: "card_action" as const, ref: "c1", text: "用户在歌曲卡片上：存为歌单《夜跑》（3 首）", data: { action: "save_playlist", playlistId: "pl_1", name: "夜跑", added: 3 } };

  beforeEach(() => {
    state.clear();
    toasts.value = [];
    vi.mocked(getAgentSession).mockReset();
    vi.mocked(postAgentNote).mockReset();
    vi.mocked(postAgentNote).mockResolvedValue({ ok: true, note: { kind: "undo", text: "" } });
    setActivePinia(createPinia());
  });

  it("a click is sent to the session and the card reads its state from it at once", async () => {
    vi.mocked(getAgentSession).mockResolvedValue(detail([]));
    const chat = useChatStore();
    await chat.open("s1");
    expect(chat.savedPlaylistOf("c1")).toBeNull();
    await chat.recordNote("s1", saved);
    expect(postAgentNote).toHaveBeenCalledWith("s1", saved);
    expect(chat.savedPlaylistOf("c1")).toEqual({ id: "pl_1", name: "夜跑" });
    // another card is not saved
    expect(chat.savedPlaylistOf("c2")).toBeNull();
  });

  it("the state comes back after a reload, from the stored notes (not from memory)", async () => {
    vi.mocked(getAgentSession).mockResolvedValue(detail([saved, { kind: "undo", text: "用户撤销了：x" }]));
    const chat = useChatStore();
    await chat.open("s1");
    expect(chat.savedPlaylistOf("c1")).toEqual({ id: "pl_1", name: "夜跑" });
    expect(chat.cardNote("c1", "save_playlist")?.text).toBe(saved.text);
    // another conversation starts clean
    vi.mocked(getAgentSession).mockResolvedValue({ ...detail([]), id: "s2" });
    await chat.open("s2");
    expect(chat.savedPlaylistOf("c1")).toBeNull();
    expect(chat.notes).toEqual([]);
  });

  it("the latest click of a kind wins, and add_to_playlist is per playlist", async () => {
    vi.mocked(getAgentSession).mockResolvedValue(detail([]));
    const chat = useChatStore();
    await chat.open("s1");
    await chat.recordNote("s1", { ...saved, data: { action: "save_playlist", playlistId: "pl_1", name: "夜跑" } });
    await chat.recordNote("s1", { ...saved, data: { action: "save_playlist", playlistId: "pl_2", name: "夜跑 2" } });
    expect(chat.savedPlaylistOf("c1")).toEqual({ id: "pl_2", name: "夜跑 2" });
    await chat.recordNote("s1", { kind: "card_action", ref: "c1", text: "加入", data: { action: "add_to_playlist", playlistId: "pl_7" } });
    expect(chat.cardNote("c1", "add_to_playlist", (d) => d.playlistId === "pl_7")).not.toBeNull();
    expect(chat.cardNote("c1", "add_to_playlist", (d) => d.playlistId === "pl_8")).toBeNull();
  });

  it("a note for a session that is not open is sent but does not touch the open one", async () => {
    vi.mocked(getAgentSession).mockResolvedValue(detail([]));
    const chat = useChatStore();
    await chat.open("s1");
    await chat.recordNote("s9", { kind: "undo", text: "用户撤销了：x" });
    expect(postAgentNote).toHaveBeenCalledWith("s9", expect.objectContaining({ kind: "undo" }));
    expect(chat.notes).toEqual([]);
    await chat.recordNote("", { kind: "undo", text: "x" });
    expect(postAgentNote).toHaveBeenCalledTimes(1);
  });

  it("when the note cannot be sent the user is told, and the card still shows what happened", async () => {
    vi.mocked(getAgentSession).mockResolvedValue(detail([]));
    vi.mocked(postAgentNote).mockRejectedValue(new ApiError(500, "{}"));
    const chat = useChatStore();
    await chat.open("s1");
    await chat.recordNote("s1", saved);
    expect(toasts.value.at(-1)?.message).toContain("没能把这一步告诉助手");
    expect(chat.savedPlaylistOf("c1")).toEqual({ id: "pl_1", name: "夜跑" });
  });

  it("works while the turn runs: no turn is started, nothing is queued", async () => {
    vi.mocked(getAgentSession).mockResolvedValue({ ...detail([]), running: true });
    vi.mocked(openAgentNdjson).mockReset();
    vi.mocked(openAgentNdjson).mockReturnValue(new Promise(() => {}));
    const chat = useChatStore();
    await chat.open("s1");
    expect(chat.running).toBe(true);
    const before = vi.mocked(openAgentNdjson).mock.calls.length;
    await chat.recordNote("s1", saved);
    expect(vi.mocked(openAgentNdjson).mock.calls.length).toBe(before);
    expect(chat.queuedText).toBe("");
    expect(chat.running).toBe(true);
    expect(postAgentNote).toHaveBeenCalledTimes(1);
  });
});
