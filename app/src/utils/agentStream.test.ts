import { describe, expect, it } from "vitest";
import {
  TOOL_ACTIONS,
  applyEvents,
  createLineParser,
  createTurnReducer,
  dropTurnTail,
  messagesToItems,
  needsModelSettings,
  songRefsOf,
  toolAction,
  type ChatItem,
  type UIMessage,
} from "./agentStream";

describe("ndjson", () => {
  it("joins a line split across chunks and skips blank lines", () => {
    const p = createLineParser();
    expect(p.push('{"type":"text","delta":"a"}\n\n{"type":')).toEqual([{ type: "text", delta: "a" }]);
    expect(p.push('"text","delta":"b"}\n')).toEqual([{ type: "text", delta: "b" }]);
    expect(p.push("\n")).toEqual([]);
    expect(p.flush()).toEqual([]);
  });

  it("flushes a trailing line with no newline", () => {
    const p = createLineParser();
    expect(p.push('{"type":"done"}')).toEqual([]);
    expect(p.flush()).toEqual([{ type: "done" }]);
  });
});

describe("events fold into a transcript", () => {
  it("accumulates text, pairs a tool call with its result, and closes on done", () => {
    const r = applyEvents([], [
      { type: "text", delta: "你" },
      { type: "text", delta: "好" },
      { type: "tool_call", id: "c", name: "search_songs", arguments: { query: "晴天" } },
      { type: "tool_result", id: "c", ok: true, result: { songs: [] } },
      { type: "text", delta: "没" },
      { type: "text", delta: "有" },
      { type: "done" },
    ]);
    expect(r.running).toBe(false);
    expect(r.items.map((i) => i.kind)).toEqual(["assistant", "tool", "assistant", "end"]);
    expect(r.items[0]).toMatchObject({ text: "你好" });
    expect(r.items[1]).toMatchObject({ phase: "done", ok: true, key: "c" });
    expect(r.items[2]).toMatchObject({ text: "没有" });
  });

  it("holds an approval until the result, and restores one from pending", () => {
    const live = applyEvents([], [
      { type: "tool_call", id: "c2", name: "create_playlist", arguments: { name: "晴天" } },
      { type: "approval", id: "c2", name: "create_playlist", risk: "write", summary: "新建歌单『晴天』" },
    ]);
    expect(live.running).toBe(true);
    expect(live.items[0]).toMatchObject({ kind: "tool", phase: "approval", summary: "新建歌单『晴天』", risk: "write" });

    const saved = messagesToItems([
      { role: "user", seq: 1, text: "建个歌单" },
      { role: "assistant", seq: 2, toolCalls: [{ id: "c2", name: "create_playlist", arguments: { name: "晴天" } }] },
    ]);
    const restored = applyEvents(dropTurnTail(saved), [
      { type: "approval", id: "c2", name: "create_playlist", risk: "destructive", summary: "删除歌单『跑步』" },
    ]);
    expect(restored.items.map((i) => i.kind)).toEqual(["user", "tool"]);
    expect(restored.items[1]).toMatchObject({ phase: "approval", risk: "destructive" });
  });

  it("pairs tool results by call id when results arrive out of order", () => {
    const r = applyEvents([], [
      { type: "tool_call", id: "a", name: "search_songs", arguments: { query: "1" } },
      { type: "tool_call", id: "b", name: "search_songs", arguments: { query: "2" } },
      { type: "tool_result", id: "b", ok: true, result: { songs: [{ name: "b" }] } },
      { type: "tool_result", id: "a", ok: true, result: { songs: [{ name: "a" }] } },
      { type: "done" },
    ]);
    const tools = r.items.filter((i) => i.kind === "tool") as { key: string; result?: { songs: { name: string }[] } }[];
    expect(tools).toHaveLength(2);
    expect(tools[0]!.key).toBe("a");
    expect(tools[0]!.result?.songs[0]?.name).toBe("a");
    expect(tools[1]!.key).toBe("b");
    expect(tools[1]!.result?.songs[0]?.name).toBe("b");
  });

  it("replays a running turn without duplicating the user message", () => {
    const saved = messagesToItems([
      { role: "user", seq: 1, text: "搜晴天" },
      { role: "assistant", seq: 2, text: "先搜一下", toolCalls: [{ id: "c", name: "search_songs", arguments: {} }] },
    ]);
    const base = dropTurnTail(saved);
    const replay = applyEvents(base, [
      { type: "text", delta: "先搜一下" },
      { type: "tool_call", id: "c", name: "search_songs", arguments: { query: "晴天" } },
      { type: "tool_result", id: "c", ok: true, result: { songs: [] } },
      { type: "done" },
    ]);
    expect(replay.items.filter((i) => i.kind === "user")).toHaveLength(1);
    expect(replay.items.filter((i) => i.kind === "tool")).toHaveLength(1);
    expect(replay.items.filter((i) => i.kind === "assistant")).toHaveLength(1);
  });

  it("surfaces an error with its hint", () => {
    const r = applyEvents([{ kind: "user", key: "u", text: "hi" }], [
      { type: "error", code: "model_not_configured", message: "还没有设置模型", hint: "请先填写接口地址和模型名" },
    ]);
    expect(r.running).toBe(false);
    expect(r.error).toEqual({ code: "model_not_configured", message: "还没有设置模型", hint: "请先填写接口地址和模型名" });
    expect(needsModelSettings(r.error?.code)).toBe(true);
    expect(needsModelSettings("model_auth")).toBe(false);
  });

  it("keeps the first version of each search group", () => {
    const refs = songRefsOf("search_songs", {
      songs: [{ versions: [{ song_ref: "s_a" }, { song_ref: "s_b" }] }, { versions: [{ song_ref: "s_c" }] }],
    });
    expect(refs).toEqual(["s_a", "s_c"]);
  });
});

describe("tool action names", () => {
  it("maps every tool to a Chinese verb", () => {
    expect(Object.keys(TOOL_ACTIONS)).toHaveLength(33);
    for (const [name, label] of Object.entries(TOOL_ACTIONS)) {
      expect(label).not.toMatch(/[_a-z]/);
      expect(toolAction(name)).toBe(label);
    }
    expect(toolAction("search_songs")).toBe("搜索歌曲");
    expect(toolAction("nope")).toBe("nope");
  });
});

describe("H1c: input sent during a turn", () => {
  it("a user event becomes a bubble in the middle of the turn", () => {
    const r = createTurnReducer([{ kind: "user", key: "u1", text: "找歌" } as ChatItem], "t");
    const { items, running } = r.push([
      { type: "text", delta: "好，" },
      { type: "user", text: "只要现场版" },
      { type: "text", delta: "只找现场版。" },
    ]);
    expect(running).toBe(true);
    expect(items.map((i) => i.kind)).toEqual(["user", "assistant", "user", "assistant"]);
    expect(items[2]).toMatchObject({ kind: "user", text: "只要现场版", queued: true });
    // the text after it opens its own segment
    expect(items[3]).toMatchObject({ kind: "assistant", text: "只找现场版。" });
  });

  it("a terminal event with next carries the text of the turn that follows", () => {
    const r = createTurnReducer([], "t");
    const state = r.push([{ type: "text", delta: "好" }, { type: "done", reason: "completed", next: true, text: "再来" }]);
    expect(state.running).toBe(false);
    expect(state.next).toBe("再来");
    expect(createTurnReducer([], "t").push([{ type: "done" }]).next).toBeUndefined();
  });

  it("reopening a running turn drops back to the message that started it, not to a queued one", () => {
    const saved = messagesToItems([
      { seq: 1, role: "user", text: "找歌" },
      { seq: 2, role: "assistant", text: "先找" },
      { seq: 3, role: "user", text: "只要现场版", queued: true },
      { seq: 4, role: "assistant", text: "好" },
    ] as UIMessage[]);
    const base = dropTurnTail(saved);
    expect(base.map((i) => i.kind)).toEqual(["user"]);
    // the replayed events bring the queued bubble back exactly once
    const replay = createTurnReducer(base, "t").push([{ type: "text", delta: "先找" }, { type: "user", text: "只要现场版" }, { type: "text", delta: "好" }]);
    expect(replay.items.filter((i) => i.kind === "user")).toHaveLength(2);
  });
});
