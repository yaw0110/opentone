import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("../api", () => ({ eventsUrl: () => "http://127.0.0.1:1/api/events?token=t" }));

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

describe("connectEvents", () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it("delivers snapshot, task and removed events", async () => {
    vi.stubGlobal("EventSource", FakeES);
    const { connectEvents } = await import("./events");
    const h = { snapshot: vi.fn(), task: vi.fn(), removed: vi.fn() };
    const stop = connectEvents(h);
    FakeES.last.emit("snapshot", { downloads: [{ id: "1" }], exports: [] });
    FakeES.last.emit("task", { id: "1", status: "done" });
    FakeES.last.emit("task", "not json");
    FakeES.last.emit("removed", { id: "1" });
    expect(h.snapshot).toHaveBeenCalledWith([{ id: "1" }], []);
    expect(h.task).toHaveBeenCalledTimes(1);
    expect(h.task).toHaveBeenCalledWith({ id: "1", status: "done" });
    expect(h.removed).toHaveBeenCalledWith("1");
    stop();
    expect(FakeES.last.closed).toBe(true);
  });

  it("reconnects with backoff after an error and stops when asked", async () => {
    vi.useFakeTimers();
    vi.stubGlobal("EventSource", FakeES);
    const { connectEvents } = await import("./events");
    FakeES.count = 0;
    const stop = connectEvents({ snapshot: vi.fn(), task: vi.fn(), removed: vi.fn() });
    FakeES.last.onerror!();
    expect(FakeES.count).toBe(1);
    vi.advanceTimersByTime(500);
    expect(FakeES.count).toBe(2);
    FakeES.last.onerror!();
    vi.advanceTimersByTime(999);
    expect(FakeES.count).toBe(2);
    vi.advanceTimersByTime(1);
    expect(FakeES.count).toBe(3);
    stop();
    FakeES.last.onerror?.();
    vi.advanceTimersByTime(60_000);
    expect(FakeES.count).toBe(3);
  });

  it("keeps retrying when EventSource cannot be constructed", async () => {
    vi.useFakeTimers();
    let n = 0;
    vi.stubGlobal(
      "EventSource",
      class {
        constructor() {
          n++;
          throw new Error("no sidecar yet");
        }
      },
    );
    const { connectEvents } = await import("./events");
    const stop = connectEvents({ snapshot: vi.fn(), task: vi.fn(), removed: vi.fn() });
    vi.advanceTimersByTime(500);
    expect(n).toBe(2);
    stop();
  });
});
