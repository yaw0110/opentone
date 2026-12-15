import { describe, expect, it } from "vitest";
import { createTurnReducer, messagesToItems, type ChatItem, type ToolItem, type UIMessage } from "./agentStream";
import { buildBlocks, continueBlockKey, fmtAttempt, fmtElapsed, fmtRetries, groupOpenByDefault, groupTitle, isStepLimited, isThinking, sessionUsage, skippedText, stepStatus, stepSummary } from "./toolSteps";

const tool = (key: string, over: Partial<ToolItem> = {}): ToolItem => ({ kind: "tool", key, name: "search_songs", arguments: {}, phase: "done", ok: true, ...over });

describe("tool steps", () => {
  it("maps a call to its status", () => {
    expect(stepStatus(tool("a", { phase: "running" }))).toBe("running");
    expect(stepStatus(tool("a", { phase: "approval" }))).toBe("approval");
    expect(stepStatus(tool("a"))).toBe("ok");
    expect(stepStatus(tool("a", { ok: false, error: { code: "rejected", message: "" } }))).toBe("rejected");
    expect(stepStatus(tool("a", { ok: false, cancelled: true, error: { code: "cancelled", message: "" } }))).toBe("cancelled");
    expect(stepStatus(tool("a", { ok: false, error: { code: "upstream_failed", message: "" } }))).toBe("error");
  });

  it("summarises the key arguments", () => {
    const label = (id: string) => ({ netease: "网易云" })[id] ?? id;
    expect(stepSummary("search_songs", { query: "晴天 周杰伦" })).toBe("「晴天 周杰伦」");
    expect(stepSummary("search_songs", { query: "晴天", platform: "netease" }, undefined, label)).toBe("「晴天」 · 网易云");
    expect(stepSummary("create_playlist", { name: "晴天合集", song_refs: ["a", "b", "c"] })).toBe("「晴天合集」 · 3 首");
    expect(stepSummary("play", { song_refs: ["a"], mode: "next" })).toBe("1 首 · 下一首播放");
    expect(stepSummary("playback_control", { action: "pause" })).toBe("暂停");
    expect(stepSummary("get_toplist_songs", { id: "3778678", platform: "netease" }, { name: "热歌榜" }, label)).toBe("「热歌榜」 · 网易云");
    // some charts come back named after the platform: say it once
    expect(stepSummary("get_toplist_songs", { id: "1", platform: "netease" }, { name: "网易云" }, label)).toBe("网易云");
    expect(stepSummary("delete_playlist", { playlist_id: "u1" })).toBe("");
    // H1f: earlier conversations
    expect(stepSummary("list_sessions", { query: "夜跑" })).toBe("「夜跑」");
    expect(stepSummary("list_sessions", {})).toBe("");
    expect(stepSummary("read_session", { session_id: "sess_a" }, { title: "夜跑歌单" })).toBe("《夜跑歌单》");
    expect(stepSummary("unknown_tool", "not json")).toBe("");
  });

  it("folds calls cut off by the step limit into one quiet line, not failed steps", () => {
    const limited = (k: string) => tool(k, { ok: false, error: { code: "step_limit", message: "步数已到上限，本轮不能再调用工具。" } });
    const items: ChatItem[] = [
      { kind: "user", key: "u1", text: "冷门歌" },
      ...Array.from({ length: 20 }, (_, i) => tool(`t${i}`)),
      ...Array.from({ length: 10 }, (_, i) => limited(`x${i}`)),
      { kind: "assistant", key: "a1", text: "好的" },
      { kind: "end", key: "e1" },
    ];
    const blocks = buildBlocks(items, false);
    expect(blocks.map((b) => b.kind)).toEqual(["user", "steps", "skipped", "assistant", "footer"]);
    const g = blocks[1] as Extract<(typeof blocks)[number], { kind: "steps" }>;
    expect(g.steps).toHaveLength(20);
    expect(groupTitle(g.steps)).toBe("执行了 20 步");
    // a session stored before D2: the old long message reads as 「步数已到上限」
    expect(blocks[2]).toEqual({ kind: "skipped", key: "s-x0", count: 10, reason: "步数已到上限" });
    expect(blocks[4]).toMatchObject({ kind: "footer", steps: 20 });
    expect(skippedText(10)).toBe("步数已到上限，后面的 10 次调用没有执行");
    // only a finished call with that code; a running call and other failures stay steps
    expect(isStepLimited(limited("x"))).toBe(true);
    expect(isStepLimited(tool("r", { phase: "running" }))).toBe(false);
    expect(isStepLimited(tool("f", { ok: false, error: { code: "upstream_failed", message: "" } }))).toBe(false);
  });

  it("says why calls were skipped, one line per reason (D2)", () => {
    const cut = (k: string, message: string) => tool(k, { ok: false, error: { code: "step_limit", message, hint: "这个调用没有执行" } });
    const items: ChatItem[] = [
      { kind: "user", key: "u1", text: "冷门歌" },
      ...Array.from({ length: 12 }, (_, i) => tool(`t${i}`)),
      cut("p0", "一轮最多 12 个调用"),
      cut("p1", "一轮最多 12 个调用"),
      tool("t12"),
      cut("r0", "已用满 8 轮"),
      { kind: "assistant", key: "a1", text: "好的" },
      { kind: "end", key: "e1" },
    ];
    const blocks = buildBlocks(items, false);
    expect(blocks.map((b) => b.kind)).toEqual(["user", "steps", "skipped", "skipped", "assistant", "footer"]);
    expect(blocks[2]).toEqual({ kind: "skipped", key: "s-p0", count: 2, reason: "一轮最多 12 个调用" });
    expect(blocks[3]).toEqual({ kind: "skipped", key: "s-r0", count: 1, reason: "已用满 8 轮" });
    expect(blocks[5]).toMatchObject({ kind: "footer", steps: 13 });
    expect(skippedText(1, "已用满 8 轮")).toBe("已用满 8 轮，后面的 1 次调用没有执行");
  });

  it("formats durations", () => {
    expect(fmtElapsed(undefined)).toBe("");
    expect(fmtElapsed(40)).toBe("<0.1 秒");
    expect(fmtElapsed(1234)).toBe("1.2 秒");
    expect(fmtElapsed(65_000)).toBe("1 分 5 秒");
  });

  it("folds consecutive calls into one group and splits groups at text", () => {
    const items: ChatItem[] = [
      { kind: "user", key: "u1", text: "建歌单" },
      tool("c1"),
      tool("c2", { name: "create_playlist" }),
      { kind: "assistant", key: "a1", text: "好了" },
      tool("c3", { name: "play" }),
      { kind: "end", key: "e1", usage: { total_tokens: 1234 } },
    ];
    const blocks = buildBlocks(items, false);
    expect(blocks.map((b) => b.kind)).toEqual(["user", "steps", "assistant", "steps", "footer"]);
    const first = blocks[1];
    if (first?.kind !== "steps") throw new Error("steps");
    expect(first.steps.map((s) => s.key)).toEqual(["c1", "c2"]);
    const foot = blocks[4];
    if (foot?.kind !== "footer") throw new Error("footer");
    expect(foot.steps).toBe(3);
    expect(foot.usage?.total_tokens).toBe(1234);
  });

  it("gives every finished turn a footer, but not the one still running", () => {
    const items: ChatItem[] = [
      { kind: "user", key: "u1", text: "一" },
      tool("c1"),
      { kind: "assistant", key: "a1", text: "好" },
      { kind: "user", key: "u2", text: "二" },
      tool("c2", { phase: "running" }),
    ];
    const blocks = buildBlocks(items, true);
    expect(blocks.filter((b) => b.kind === "footer").map((b) => b.key)).toEqual(["f-u1"]);
    // a turn with no tools and no usage needs no footer
    expect(buildBlocks([{ kind: "user", key: "u", text: "hi" }, { kind: "assistant", key: "a", text: "嗨" }], false).some((b) => b.kind === "footer")).toBe(false);
  });

  it("marks only the last assistant text as streaming, and only while running", () => {
    const items: ChatItem[] = [
      { kind: "user", key: "u1", text: "一" },
      { kind: "assistant", key: "a1", text: "第一段" },
      tool("c1"),
      { kind: "assistant", key: "a2", text: "第二" },
    ];
    const live = buildBlocks(items, true).filter((b) => b.kind === "assistant");
    expect(live.map((b) => (b.kind === "assistant" ? b.streaming : null))).toEqual([false, true]);
    expect(buildBlocks(items, false).some((b) => b.kind === "assistant" && b.streaming)).toBe(false);
  });

  it("opens a group while something in it is live, and titles it", () => {
    expect(groupOpenByDefault([tool("a"), tool("b")])).toBe(false);
    expect(groupOpenByDefault([tool("a"), tool("b", { phase: "running" })])).toBe(true);
    expect(groupOpenByDefault([tool("a"), tool("b", { phase: "approval" })])).toBe(true);
    expect(groupTitle([tool("a"), tool("b"), tool("c")])).toBe("执行了 3 步");
    expect(groupTitle([tool("a"), tool("b", { phase: "running" })])).toBe("正在执行 · 1/2 步");
    expect(groupTitle([tool("a"), tool("b", { ok: false, error: { code: "rejected", message: "" } })])).toBe("执行了 2 步，1 步未完成");
  });

  it("shows the thinking placeholder between outputs", () => {
    expect(isThinking([{ kind: "user", key: "u", text: "hi" }], true)).toBe(true);
    expect(isThinking([{ kind: "user", key: "u", text: "hi" }], false)).toBe(false);
    expect(isThinking([tool("c")], true)).toBe(true);
    expect(isThinking([tool("c", { phase: "running" })], true)).toBe(false);
    expect(isThinking([{ kind: "assistant", key: "a", text: "正在" }], true)).toBe(false);
  });
});

describe("incremental turn reducer", () => {
  it("keeps untouched items identical so long chats re-render only what changed", () => {
    const base: ChatItem[] = [
      { kind: "user", key: "u1", text: "旧消息" },
      tool("old"),
    ];
    let t = 0;
    const turn = createTurnReducer(base, "g1", () => (t += 500));
    const a = turn.push([{ type: "text", delta: "你" }]);
    const b = turn.push([{ type: "text", delta: "好" }]);
    expect(b.items[0]).toBe(a.items[0]);
    expect(b.items[1]).toBe(a.items[1]);
    expect(b.items[2]).not.toBe(a.items[2]);
    expect(b.items[2]).toMatchObject({ kind: "assistant", text: "你好", key: "g1-seg-1" });
  });

  it("times a call: the sidecar's duration wins, otherwise the client measures", () => {
    let now = 1000;
    const turn = createTurnReducer([], "g2", () => now);
    turn.push([{ type: "tool_call", id: "a", name: "search_songs", arguments: {} }]);
    now = 2500;
    const r1 = turn.push([{ type: "tool_result", id: "a", ok: true, result: {} }]);
    expect((r1.items[0] as ToolItem).durationMs).toBe(1500);
    turn.push([{ type: "tool_call", id: "b", name: "play", arguments: {} }]);
    const r2 = turn.push([{ type: "tool_result", id: "b", ok: true, result: {}, durationMs: 42 }]);
    expect((r2.items[1] as ToolItem).durationMs).toBe(42);
  });

  it("keeps text keys unique across turns and ends with the usage", () => {
    const one = createTurnReducer([], "g1").push([{ type: "text", delta: "a" }, { type: "done" }]).items;
    const two = createTurnReducer(one, "g2").push([{ type: "text", delta: "b" }, { type: "done", usage: { total_tokens: 9 } }]).items;
    const keys = two.map((i) => i.key);
    expect(new Set(keys).size).toBe(keys.length);
    expect(two.at(-1)).toMatchObject({ kind: "end", usage: { total_tokens: 9 } });
  });
});

describe("show_songs in the thread", () => {
  it("breaks out of the step group as its own card and is not counted as a step", () => {
    const items: ChatItem[] = [
      { kind: "user", key: "u1", text: "推荐几首" },
      tool("t1"),
      tool("t2", { name: "get_playlist_songs" }),
      tool("c1", { name: "show_songs", arguments: { song_refs: ["s_1"], title: "写代码" } }),
      tool("c2", { name: "show_songs", arguments: { song_refs: ["s_2"] } }),
      tool("t3", { name: "get_lyrics" }),
      { kind: "assistant", key: "a1", text: "挑好了" },
      { kind: "end", key: "e1" },
    ];
    const blocks = buildBlocks(items, false);
    expect(blocks.map((b) => b.kind)).toEqual(["user", "steps", "songs", "songs", "steps", "assistant", "footer"]);
    expect(blocks[1]).toMatchObject({ steps: [{ key: "t1" }, { key: "t2" }] });
    expect(blocks[2]).toMatchObject({ key: "c-c1", step: { key: "c1" } });
    expect(blocks[6]).toMatchObject({ kind: "footer", steps: 3 });
    expect(stepSummary("show_songs", { title: "写代码" })).toBe("「写代码」");
    expect(stepSummary("show_songs", { song_refs: ["a", "b"] })).toBe("2 首");
  });
});


describe("session token total", () => {
  it("adds every finished turn's usage; none reported is null", () => {
    const items: ChatItem[] = [
      { kind: "user", key: "u1", text: "a" },
      { kind: "end", key: "e1", usage: { prompt_tokens: 1000, completion_tokens: 50, total_tokens: 1050 } },
      { kind: "user", key: "u2", text: "b" },
      { kind: "end", key: "e2" },
      { kind: "user", key: "u3", text: "c" },
      { kind: "end", key: "e3", usage: { prompt_tokens: 200, completion_tokens: 10 } },
    ];
    expect(sessionUsage(items)).toEqual({ prompt: 1200, completion: 60, total: 1260, cached: 0, turns: 2, cacheReported: false });
    expect(sessionUsage([{ kind: "user", key: "u", text: "x" }])).toBeNull();
  });
});

describe("step group title (F14)", () => {
  it("a group waiting for approval says so", () => {
    expect(groupTitle([tool("a"), tool("b", { phase: "approval" })])).toBe("等待确认 · 1/2 步");
    expect(groupTitle([tool("a", { phase: "running" }), tool("b", { phase: "approval" })])).toBe("等待确认 · 0/2 步");
  });
  it("cancelled steps count as not done", () => {
    const cancelled = tool("c", { ok: false, cancelled: true, error: { code: "cancelled", message: "" } });
    expect(groupTitle([tool("a"), cancelled])).toBe("执行了 2 步，1 步未完成");
  });
});

describe("per-request usage from a reloaded session", () => {
  it("counts every model round exactly once", () => {
    const msgs = [
      { seq: 1, role: "user", text: "hi", createdAt: 0 },
      { seq: 2, role: "assistant", toolCalls: [{ id: "c1", name: "search_songs", arguments: {} }], usage: { prompt_tokens: 100, completion_tokens: 10, total_tokens: 110, cached: 0, cacheReported: true }, createdAt: 0 },
      { seq: 3, role: "tool", id: "c1", name: "search_songs", ok: true, result: {}, createdAt: 0 },
      { seq: 4, role: "assistant", text: "done", usage: { prompt_tokens: 200, completion_tokens: 20, total_tokens: 220, cached: 100, cacheReported: true }, createdAt: 0 },
    ] as unknown as UIMessage[];
    const items = messagesToItems(msgs);
    const u = sessionUsage(items)!;
    expect([u.prompt, u.completion, u.cached, u.turns]).toEqual([300, 30, 100, 1]);
    const footer = buildBlocks(items, false).find((b) => b.kind === "footer");
    expect(footer && footer.kind === "footer" ? footer.usage?.prompt_tokens : -1).toBe(300);
  });
});

describe("live compaction", () => {
  it("a compaction event becomes a divider block where it happened", () => {
    const r = createTurnReducer([{ kind: "user", key: "u1", text: "hi" } as ChatItem], "t");
    const { items } = r.push([{ type: "compaction" }, { type: "text", delta: "好" }, { type: "done" }]);
    expect(items.map((it) => it.kind)).toEqual(["user", "compaction", "assistant", "end"]);
    expect(buildBlocks(items, false).some((b) => b.kind === "compaction")).toBe(true);
  });
});

describe("H1c: queued messages and the 「继续」 note", () => {
  const msgs = [
    { seq: 1, role: "user", text: "找晴天", createdAt: 0 },
    { seq: 2, role: "assistant", toolCalls: [{ id: "c1", name: "search_songs", arguments: {} }], createdAt: 0 },
    { seq: 3, role: "tool", id: "c1", name: "search_songs", ok: true, result: {}, createdAt: 0 },
    { seq: 4, role: "user", text: "只要现场版", queued: true, createdAt: 0 },
    { seq: 5, role: "assistant", text: "好", usage: { total_tokens: 20 }, createdAt: 0 },
  ] as unknown as UIMessage[];

  it("a message sent during a turn is a bubble in the middle of it, not a new turn", () => {
    const items = messagesToItems(msgs);
    expect(items.filter((i) => i.kind === "user").map((i) => (i as { queued?: boolean }).queued)).toEqual([undefined, true]);
    const kinds = buildBlocks(items, false).map((b) => b.kind);
    // one footer for the whole turn, after the last bubble and answer
    expect(kinds).toEqual(["user", "steps", "user", "assistant", "footer"]);
    expect(sessionUsage(items)?.turns).toBe(1);
  });

  it("a turn that used up its steps says so, and only the last turn offers 「继续」", () => {
    const stopped = (reason: string): UIMessage[] =>
      [
        { seq: 1, role: "user", text: "一批歌", createdAt: 0 },
        { seq: 2, role: "assistant", text: "先到这里", reason, createdAt: 0 },
      ] as unknown as UIMessage[];
    let blocks = buildBlocks(messagesToItems(stopped("limit")), false);
    expect(blocks.map((b) => b.kind)).toEqual(["user", "assistant", "stopped"]);
    expect(blocks[2]).toMatchObject({ kind: "stopped", reason: "limit" });
    expect(continueBlockKey(blocks)).toBe(blocks[2]!.key);
    blocks = buildBlocks(messagesToItems(stopped("truncated")), false);
    expect(blocks[2]).toMatchObject({ kind: "stopped", reason: "truncated" });

    // a later turn takes the button away from the earlier note
    const later = [...stopped("limit"), { seq: 3, role: "user", text: "继续", createdAt: 0 }, { seq: 4, role: "assistant", text: "好了", createdAt: 0 }] as unknown as UIMessage[];
    const b2 = buildBlocks(messagesToItems(later), false);
    expect(b2.some((b) => b.kind === "stopped")).toBe(true);
    expect(continueBlockKey(b2)).toBe("");
    // a completed turn has no note at all
    expect(buildBlocks(messagesToItems([{ seq: 1, role: "user", text: "hi", createdAt: 0 }, { seq: 2, role: "assistant", text: "好", createdAt: 0 }] as unknown as UIMessage[]), false).some((b) => b.kind === "stopped")).toBe(false);
  });

  it("a live done with reason limit ends in the same note", () => {
    const r = createTurnReducer([{ kind: "user", key: "u1", text: "hi" } as ChatItem], "t");
    const { items } = r.push([{ type: "text", delta: "先到这里" }, { type: "done", reason: "limit" }]);
    const blocks = buildBlocks(items, false);
    expect(blocks.map((b) => b.kind)).toEqual(["user", "assistant", "stopped"]);
    // reasons that are not a stop short leave no note
    const ok = createTurnReducer([{ kind: "user", key: "u1", text: "hi" } as ChatItem], "t").push([{ type: "text", delta: "好" }, { type: "done", reason: "completed" }]);
    expect(buildBlocks(ok.items, false).some((b) => b.kind === "stopped")).toBe(false);
  });
});

describe("H1e: retried model requests in the footer", () => {
  const saved = (): UIMessage[] =>
    [
      { seq: 1, role: "user", text: "找歌", createdAt: 0 },
      { seq: 2, role: "assistant", toolCalls: [{ id: "c1", name: "search_songs", arguments: {} }], attempts: [{ code: "model_server", delayMs: 2000 }], createdAt: 0 },
      { seq: 3, role: "tool", id: "c1", name: "search_songs", ok: true, createdAt: 0 },
      { seq: 4, role: "assistant", text: "找到了", attempts: [{ code: "model_unreachable", delayMs: 4000 }], createdAt: 0 },
      { seq: 5, role: "user", text: "再找", createdAt: 0 },
      { seq: 6, role: "assistant", text: "好", createdAt: 0 },
    ] as unknown as UIMessage[];

  it("a saved turn's footer lists every failed try of that turn, in order, and only that turn's", () => {
    const blocks = buildBlocks(messagesToItems(saved()), false);
    const feet = blocks.filter((b) => b.kind === "footer");
    // the first turn has a footer with both tries (one from a tool round, one from the answer); the second has none
    expect(feet).toHaveLength(1);
    expect(feet[0]).toMatchObject({ kind: "footer", steps: 1, attempts: [{ code: "model_server", delayMs: 2000 }, { code: "model_unreachable", delayMs: 4000 }] });
  });

  it("a turn that was retried but has nothing else to count still gets the footer", () => {
    const blocks = buildBlocks(
      messagesToItems([{ seq: 1, role: "user", text: "hi", createdAt: 0 }, { seq: 2, role: "assistant", text: "好", attempts: [{ code: "model_server", delayMs: 2000 }], createdAt: 0 }] as unknown as UIMessage[]),
      false,
    );
    expect(blocks.map((b) => b.kind)).toEqual(["user", "assistant", "footer"]);
  });

  it("a live turn collects retry events and shows them once it is done, not while it runs", () => {
    const base = [{ kind: "user", key: "u1", text: "hi" } as ChatItem];
    const events = [
      { type: "retry", code: "model_server", attempt: 1, delayMs: 2000, message: "x" },
      { type: "retry", code: "model_rate_limited", attempt: 2, delayMs: 4000, message: "y" },
      { type: "text", delta: "好" },
    ];
    const live = createTurnReducer(base, "t").push(events);
    expect(buildBlocks(live.items, true).some((b) => b.kind === "footer")).toBe(false);
    const done = createTurnReducer(base, "t").push([...events, { type: "done" }]);
    const foot = buildBlocks(done.items, false).find((b) => b.kind === "footer");
    expect(foot).toMatchObject({ attempts: [{ code: "model_server", delayMs: 2000 }, { code: "model_rate_limited", delayMs: 4000 }] });
    // no retry, no attempts
    expect(buildBlocks(createTurnReducer(base, "t").push([{ type: "text", delta: "好" }, { type: "done" }]).items, false).some((b) => b.kind === "footer")).toBe(false);
  });

  it("words the tries for the expandable list", () => {
    expect(fmtRetries([{ code: "a", delayMs: 1 }, { code: "b", delayMs: 1 }])).toBe("重试过 2 次");
    expect(fmtAttempt({ code: "model_server", delayMs: 2000 }, 0)).toBe("第 1 次：模型服务出错，等了 2.0 秒再试");
    expect(fmtAttempt({ code: "model_unreachable", delayMs: 4000 }, 1)).toBe("第 2 次：连不上模型服务，等了 4.0 秒再试");
    expect(fmtAttempt({ code: "weird", delayMs: 0 }, 0)).toBe("第 1 次：出错（weird），等了 <0.1 秒再试");
    expect(fmtAttempt({ code: "", delayMs: Number.NaN }, 2)).toBe("第 3 次：出错");
  });
});
