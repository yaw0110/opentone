import { afterEach, describe, expect, it, vi } from "vitest";

const ack = vi.hoisted(() => vi.fn(async (_body?: unknown) => {}));

vi.mock("../api", () => ({
  agentEventsUrl: () => "http://127.0.0.1:1/api/agent/events?token=t",
  agentAck: (body: { id: string; ok: boolean; result?: unknown; error?: string }) => ack(body),
}));

class FakeES {
  static last: FakeES;
  static count = 0;
  listeners = new Map<string, (ev: { data: string }) => void>();
  onerror: (() => void) | null = null;
  closed = false;
  constructor(public url: string) {
    FakeES.last = this;
    FakeES.count++;
  }
  addEventListener(name: string, fn: (ev: { data: string }) => void) {
    this.listeners.set(name, fn);
  }
  emit(name: string, data: unknown) {
    this.listeners.get(name)?.({ data: typeof data === "string" ? data : JSON.stringify(data) });
  }
  close() {
    this.closed = true;
  }
}

describe("connectAgent", () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    ack.mockClear();
  });

  it("runs a command and posts the ack", async () => {
    vi.stubGlobal("EventSource", FakeES);
    const { connectAgent } = await import("./agentChannel");
    const stop = connectAgent(async (cmd) => ({ ok: true, result: { op: cmd.op } }));
    FakeES.last.emit("command", { id: "c1", op: "player.state", args: {} });
    FakeES.last.emit("command", "not json");
    await vi.waitFor(() => expect(ack).toHaveBeenCalledWith({ id: "c1", ok: true, result: { op: "player.state" }, error: undefined }));
    stop();
    expect(FakeES.last.closed).toBe(true);
  });

  // Q1: the window learns which conversation an in-app agent command belongs to; nobody else gets one.
  it("passes the session of an app command, and only of an app command", async () => {
    vi.stubGlobal("EventSource", FakeES);
    const { connectAgent } = await import("./agentChannel");
    const seen: Array<{ id: string; source?: string; session?: string }> = [];
    const stop = connectAgent(async (cmd) => {
      seen.push({ id: cmd.id, source: cmd.source, session: cmd.session });
      return { ok: true };
    });
    FakeES.last.emit("command", { id: "a", op: "player.play", args: {}, source: "app", session: "s1" });
    FakeES.last.emit("command", { id: "b", op: "player.play", args: {}, source: "mcp", session: "s1" });
    FakeES.last.emit("command", { id: "c", op: "player.play", args: {}, source: "app", session: 7 });
    FakeES.last.emit("command", { id: "d", op: "player.play", args: {}, source: "app" });
    await vi.waitFor(() => expect(seen).toHaveLength(4));
    expect(seen).toEqual([
      { id: "a", source: "app", session: "s1" },
      { id: "b", source: "mcp", session: undefined },
      { id: "c", source: "app", session: undefined },
      { id: "d", source: "app", session: undefined },
    ]);
    stop();
  });

  it("reconnects after an error until stopped", async () => {
    vi.useFakeTimers();
    vi.stubGlobal("EventSource", FakeES);
    const { connectAgent } = await import("./agentChannel");
    FakeES.count = 0;
    const stop = connectAgent(async () => ({ ok: true }));
    FakeES.last.onerror!();
    await vi.advanceTimersByTimeAsync(500);
    expect(FakeES.count).toBe(2);
    stop();
    FakeES.last.onerror?.();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(FakeES.count).toBe(2);
  });

  // H1b: an outside caller's name travels to the window so the rows it writes are filed under it.
  it("passes who an outside caller is, only for mcp and cli and only in the expected shape", async () => {
    vi.stubGlobal("EventSource", FakeES);
    const { connectAgent } = await import("./agentChannel");
    const seen: Record<string, string | undefined> = {};
    const stop = connectAgent(async (cmd) => {
      seen[cmd.id] = cmd.by;
      return { ok: true };
    });
    const send = (id: string, source: string, by: unknown) => FakeES.last.emit("command", { id, op: "playlist.add", args: {}, source, by });
    send("a", "mcp", "mcp:Cursor%20%E5%AE%A2");
    send("b", "cli", "cli");
    send("c", "app", "mcp:Cursor");
    send("d", "mcp", "root");
    send("e", "mcp", "mcp:has space");
    send("f", "mcp", 5);
    await vi.waitFor(() => expect(Object.keys(seen)).toHaveLength(6));
    expect(seen).toEqual({ a: "mcp:Cursor%20%E5%AE%A2", b: "cli", c: undefined, d: undefined, e: undefined, f: undefined });
    stop();
  });
});
